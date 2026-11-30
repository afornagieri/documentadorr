package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/afornagieri/documentadorr/internal/app"
	"github.com/afornagieri/documentadorr/internal/copilotcli"
	"github.com/afornagieri/documentadorr/internal/workflow"
)

func main() {
	configPath := flag.String("config", "documentadorr.json", "path to the application configuration")
	request := flag.String("request", "", "documentation request")
	appPath := flag.String("app-path", "", "path to the application to document")
	modelName := flag.String("model", "", "Copilot model identifier; defaults to the Copilot CLI selection")
	copilotExecutable := flag.String("copilot-cli", "", "Copilot CLI executable path")
	flag.Parse()
	if strings.TrimSpace(*request) == "" {
		fail(errors.New("provide a request with -request"))
	}
	config, err := app.LoadConfig(*configPath)
	if err != nil {
		fail(err)
	}
	if *appPath != "" {
		config.CopilotCLI.AppDirectory = *appPath
	}
	if *modelName != "" {
		config.CopilotCLI.Model = *modelName
	}
	if *copilotExecutable != "" {
		config.CopilotCLI.Executable = *copilotExecutable
	}
	model, err := copilotcli.New(copilotcli.Config{
		Executable:     config.CopilotCLI.Executable,
		Model:          config.CopilotCLI.Model,
		AgentDirectory: config.CopilotCLI.AgentDirectory,
		AppDirectory:   config.CopilotCLI.AppDirectory,
	})
	if err != nil {
		fail(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, config, model, *request); err != nil {
		fail(err)
	}
}

type modelClient interface {
	Complete(context.Context, string, string) (string, error)
}

func run(ctx context.Context, config app.Config, model modelClient, request string) error {
	routeName := config.SelectRoute(request)
	route, err := config.WorkflowRoute(routeName)
	if err != nil {
		return err
	}
	sessionDir, err := newSessionDir()
	if err != nil {
		return err
	}
	reader := bufio.NewReader(os.Stdin)
	var initial []workflow.Result
	resultNumber := 0
	for {
		outcome, err := workflow.Execute(ctx, workflow.Options{
			Route: route, Prompts: config.Prompts, Premises: config.Premises,
			Knowledge: config.KnowledgeSources(), Request: request, Retries: config.Retries,
			InitialResults: initial,
			RunAgent: func(ctx context.Context, name, prompt string) (string, error) {
				profile, ok := config.AgentProfile(name)
				if !ok {
					return "", fmt.Errorf("agent profile %q is not configured", name)
				}
				return model.Complete(ctx, profile.CLIName, prompt)
			},
			OnProgress: func(progress workflow.Progress) error {
				if progress.Attempt == 0 {
					if progress.Turn > 0 {
						fmt.Fprintf(os.Stderr, "Running %s (turn %d/%d)\n", progress.Agent, progress.Turn, progress.TotalTurns)
					} else {
						fmt.Fprintf(os.Stderr, "Running %s\n", progress.Agent)
					}
				} else {
					fmt.Fprintf(os.Stderr, "Retry %d/%d: %s\n", progress.Attempt, progress.Retries, progress.Agent)
				}
				return nil
			},
			PersistResult: func(result workflow.Result, completed, pending []string) error {
				resultNumber++
				filename := fmt.Sprintf("%03d_%s.md", resultNumber, safeName(result.Agent))
				content := fmt.Sprintf("# %s\n\nduration: %s\ncompleted: %s\n\n%s\n", result.Agent, result.Duration, time.Now().Format(time.RFC3339), result.Content)
				if err := os.WriteFile(filepath.Join(sessionDir, filename), []byte(content), 0o600); err != nil {
					return err
				}
				return nil
			},
		})
		if err != nil {
			return err
		}
		if outcome.WaitingFor == "" {
			if err := os.WriteFile(filepath.Join(sessionDir, "final.md"), []byte(outcome.Final+"\n"), 0o600); err != nil {
				return err
			}
			fmt.Println(outcome.Final)
			fmt.Fprintf(os.Stderr, "Session records: %s\n", sessionDir)
			return nil
		}
		question := strings.TrimSpace(strings.TrimPrefix(outcome.Final, "WAITING_FOR_HUMAN:"))
		fmt.Fprintf(os.Stderr, "\n%s needs your input:\n%s\n> ", outcome.WaitingFor, question)
		answer, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if strings.TrimSpace(answer) == "" {
			return fmt.Errorf("human input is required to continue; results are in %s", sessionDir)
		}
		initial = outcome.Results
		request += "\n\nAdditional context from the person:\n" + strings.TrimSpace(answer)
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("input ended before the workflow could resume; results are in %s", sessionDir)
		}
	}
}

func newSessionDir() (string, error) {
	root := filepath.Join(".documentadorr", "sessions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	for suffix := 0; ; suffix++ {
		name := time.Now().Format("20060102_150405")
		if suffix > 0 {
			name += fmt.Sprintf("_%02d", suffix+1)
		}
		directory := filepath.Join(root, "session_"+name)
		if err := os.Mkdir(directory, 0o700); err == nil {
			return directory, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
}

func safeName(value string) string {
	var result strings.Builder
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' {
			result.WriteRune(char)
		} else {
			result.WriteByte('_')
		}
	}
	return strings.Trim(result.String(), "_")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "documentadorr:", err)
	os.Exit(1)
}
