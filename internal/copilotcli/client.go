package copilotcli

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type Config struct {
	Executable     string
	Model          string
	AgentDirectory string
}

type Client struct {
	executable string
	model      string
	agentDir   string
	prefixArgs []string
}

func New(config Config) (*Client, error) {
	executable := strings.TrimSpace(config.Executable)
	if executable == "" {
		executable = "copilot"
	}
	if strings.TrimSpace(config.AgentDirectory) == "" {
		return nil, fmt.Errorf("Copilot CLI agent directory is required")
	}
	resolved, err := exec.LookPath(executable)
	if err != nil {
		return nil, fmt.Errorf("Copilot CLI executable %q not found: %w", executable, err)
	}
	return &Client{
		executable: resolved,
		model:      strings.TrimSpace(config.Model),
		agentDir:   config.AgentDirectory,
	}, nil
}

func (c *Client) Complete(ctx context.Context, agent, prompt string) (string, error) {
	args := append([]string(nil), c.prefixArgs...)
	args = append(args,
		"--add-dir", c.agentDir,
		"--agent", agent,
		"--allow-all-tools",
		"--disable-builtin-mcps",
		"--no-custom-instructions",
		"--no-ask-user",
		"--silent",
		"--prompt", strings.TrimSpace(prompt),
	)
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	command := exec.CommandContext(ctx, c.executable, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message != "" {
			return "", fmt.Errorf("Copilot CLI failed: %w: %s", err, message)
		}
		return "", fmt.Errorf("Copilot CLI failed: %w", err)
	}
	result := strings.TrimSpace(string(output))
	if result == "" {
		return "", fmt.Errorf("Copilot CLI returned no output")
	}
	return result, nil
}
