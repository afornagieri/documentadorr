package app

import (
	"path/filepath"
	"testing"
)

func TestLoadExampleConfig(t *testing.T) {
	config, err := LoadConfig(filepath.Join("..", "..", "documentadorr.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := config.SelectRoute("Escreva um README para o projeto"); got != "documentation" {
		t.Fatalf("selected route = %q", got)
	}
	profile, ok := config.AgentProfile("WRITER")
	if !ok || profile.CLIName != "Writer" || profile.ProfileFile == "" {
		t.Fatal("writer profile was not loaded")
	}
	if sources := config.KnowledgeSources(); len(sources) != 1 || sources[0].Content == "" {
		t.Fatal("knowledge source was not loaded")
	}
	if route, err := config.WorkflowRoute("documentation"); err != nil || route.Dialogue == nil {
		t.Fatalf("documentation route was not loaded: route=%+v err=%v", route, err)
	}
}

func TestRoutePriorityAndDeterministicTieBreak(t *testing.T) {
	config := Config{Routes: map[string]Route{
		"zeta":  {Priority: 1, IntentPatterns: []string{"docs"}},
		"alpha": {Priority: 1, IntentPatterns: []string{"docs"}},
		"high":  {Priority: 2, IntentPatterns: []string{"docs"}},
	}}
	if got := config.SelectRoute("docs"); got != "high" {
		t.Fatalf("selected route = %q, want high", got)
	}
	delete(config.Routes, "high")
	if got := config.SelectRoute("docs"); got != "alpha" {
		t.Fatalf("selected route = %q, want alpha for equal priorities", got)
	}
}
