package copilotcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopilotCLIHelperProcess(t *testing.T) {
	if os.Getenv("DOCUMENTADORR_COPILOT_HELPER") != "1" {
		return
	}
	args := strings.Join(os.Args, " ")
	if !strings.Contains(args, "--prompt") || !strings.Contains(args, "--agent Writer") || !strings.Contains(args, "Write documentation") {
		os.Exit(2)
	}
	for _, required := range []string{"--add-dir", "--allow-all-tools", "--disable-builtin-mcps", "--no-custom-instructions", "--no-ask-user", "--silent"} {
		if !strings.Contains(args, required) {
			os.Exit(5)
		}
	}
	model := os.Getenv("DOCUMENTADORR_EXPECTED_MODEL")
	if model != "" && !strings.Contains(args, "--model "+model) {
		os.Exit(3)
	}
	if model == "" && strings.Contains(args, "--model") {
		os.Exit(4)
	}
	appDir := os.Getenv("DOCUMENTADORR_EXPECTED_APP_DIR")
	expectedAddDirs := 1
	if appDir != "" {
		expectedAddDirs = 2
	}
	addDirs := 0
	for index, arg := range os.Args {
		if arg == "--add-dir" {
			addDirs++
			if appDir != "" && index+1 < len(os.Args) && os.Args[index+1] == appDir {
				appDir = ""
			}
		}
	}
	if addDirs != expectedAddDirs || appDir != "" {
		os.Exit(6)
	}
	_, _ = os.Stdout.WriteString("Copilot answer\n")
	os.Exit(0)
}

func TestCompleteUsesCopilotCLIAndOptionalModel(t *testing.T) {
	t.Setenv("DOCUMENTADORR_COPILOT_HELPER", "1")
	t.Setenv("DOCUMENTADORR_EXPECTED_APP_DIR", "")

	for _, model := range []string{"claude-sonnet-4.5", ""} {
		t.Run(model, func(t *testing.T) {
			t.Setenv("DOCUMENTADORR_EXPECTED_MODEL", model)
			client := &Client{
				executable: os.Args[0],
				model:      model,
				agentDir:   "/tmp/documentadorr-agents",
				prefixArgs: []string{"-test.run=TestCopilotCLIHelperProcess", "--"},
			}
			output, err := client.Complete(context.Background(), "Writer", "Write documentation")
			if err != nil {
				t.Fatal(err)
			}
			if output != "Copilot answer" {
				t.Fatalf("output = %q", output)
			}
		})
	}
}

func TestCompleteAddsApplicationDirectory(t *testing.T) {
	t.Setenv("DOCUMENTADORR_COPILOT_HELPER", "1")
	appDir := t.TempDir()
	t.Setenv("DOCUMENTADORR_EXPECTED_APP_DIR", appDir)

	client := &Client{
		executable: os.Args[0],
		agentDir:   "/tmp/documentadorr-agents",
		appDir:     appDir,
		prefixArgs: []string{"-test.run=TestCopilotCLIHelperProcess", "--"},
	}
	if _, err := client.Complete(context.Background(), "Writer", "Write documentation"); err != nil {
		t.Fatal(err)
	}
}

func TestNewReportsMissingCopilotCLI(t *testing.T) {
	if _, err := New(Config{Executable: "missing-documentadorr-copilot-cli", AgentDirectory: "/tmp"}); err == nil {
		t.Fatal("expected missing executable error")
	}
}

func TestNewRejectsInvalidApplicationDirectory(t *testing.T) {
	for _, appDir := range []string{filepath.Join(t.TempDir(), "missing"), "  "} {
		if _, err := New(Config{
			Executable:     os.Args[0],
			AgentDirectory: "/tmp/documentadorr-agents",
			AppDirectory:   appDir,
		}); err == nil {
			t.Fatalf("expected invalid application directory error for %q", appDir)
		}
	}
}
