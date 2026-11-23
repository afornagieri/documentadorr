package workflow

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func testOptions() Options {
	return Options{
		Route: Route{
			Agents:     []string{"writer", "reviewer", "synthesizer"},
			FinalAgent: "synthesizer",
			Dialogue:   &Dialogue{Agents: [2]string{"writer", "reviewer"}, Rounds: 2},
		},
		Prompts: Prompts{
			DialogueTurn:           "{{request}}|{{transcript}}|{{instruction}}|{{escalation}}",
			DialogueTranscriptItem: "{{n}}:{{agent}}={{content}}",
			DialogueEmpty:          "empty",
			DialogueFirst:          "first",
			DialogueNext:           "turn {{turn}}/{{total}}",
			DialogueLast:           "last",
			Escalation:             "ask",
			FinalAgent:             "{{request}}|{{results}}",
			FinalAgentItem:         "{{agent}}={{content}}",
		},
		Request:       "request {{transcript}}",
		Retries:       1,
		OnProgress:    func(Progress) error { return nil },
		PersistResult: func(Result, []string, []string) error { return nil },
	}
}

func TestDialogueAndFinalPrompt(t *testing.T) {
	options := testOptions()
	var calls, prompts []string
	var pending [][]string
	options.RunAgent = func(_ context.Context, agent, prompt string) (string, error) {
		calls = append(calls, agent)
		prompts = append(prompts, prompt)
		return fmt.Sprintf("result-%d", len(calls)), nil
	}
	options.PersistResult = func(_ Result, _ []string, remaining []string) error {
		pending = append(pending, remaining)
		return nil
	}
	outcome, err := Execute(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"writer", "reviewer", "writer", "reviewer", "writer", "synthesizer"}
	if !reflect.DeepEqual(calls, want) || outcome.Final != "result-6" {
		t.Fatalf("calls=%v outcome=%+v", calls, outcome)
	}
	if !strings.HasPrefix(prompts[0], "request {{transcript}}|empty|first|ask") {
		t.Fatalf("first prompt: %q", prompts[0])
	}
	if !strings.Contains(prompts[4], "1:writer=result-1") ||
		!strings.Contains(prompts[4], "turn 5/5 last") ||
		!strings.Contains(prompts[5], "reviewer=result-4") ||
		!strings.Contains(prompts[5], "writer=result-5") {
		t.Fatalf("unexpected dialogue or final prompt: %q, %q", prompts[4], prompts[5])
	}
	if !reflect.DeepEqual(pending[0], want[1:]) || len(pending[5]) != 0 {
		t.Fatalf("pending checkpoints: %v", pending)
	}
}

func TestDefaultPremisesAndAgentSpecificKnowledge(t *testing.T) {
	options := testOptions()
	options.Route = Route{Agents: []string{"writer", "reviewer"}, FinalAgent: "reviewer"}
	options.Premises = []Premise{{Title: "Escopo", Text: "Não invente fatos."}}
	options.Knowledge = []KnowledgeSource{{Title: "Guia interno", Content: "Critério verificável.", Agents: []string{"reviewer"}}}
	var prompts = map[string]string{}
	options.RunAgent = func(_ context.Context, agent, prompt string) (string, error) {
		prompts[agent] = prompt
		return agent + " result", nil
	}
	if _, err := Execute(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"writer", "reviewer"} {
		if !strings.Contains(prompts[agent], "Cinco princípios para uma boa documentação") ||
			!strings.Contains(prompts[agent], "Não invente fatos.") {
			t.Fatalf("premises missing for %s: %q", agent, prompts[agent])
		}
	}
	if strings.Contains(prompts["writer"], "Guia interno") || !strings.Contains(prompts["reviewer"], "Critério verificável.") {
		t.Fatalf("knowledge scope incorrect: writer=%q reviewer=%q", prompts["writer"], prompts["reviewer"])
	}
}

func TestHumanPauseAndResume(t *testing.T) {
	options := testOptions()
	var calls []string
	options.RunAgent = func(_ context.Context, agent, _ string) (string, error) {
		calls = append(calls, agent)
		if len(calls) == 2 {
			return " WAITING_FOR_HUMAN: qual público? ", nil
		}
		return "result", nil
	}
	outcome, err := Execute(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.WaitingFor != "reviewer" || len(outcome.Results) != 1 || outcome.Final != "WAITING_FOR_HUMAN: qual público?" {
		t.Fatalf("pause: %+v", outcome)
	}
	options.InitialResults = outcome.Results
	options.Request += "\nAdditional context supplied by the person: pessoas iniciantes"
	calls = nil
	options.RunAgent = func(_ context.Context, agent, prompt string) (string, error) {
		calls = append(calls, agent)
		if !strings.Contains(prompt, "pessoas iniciantes") {
			t.Error("missing human context")
		}
		return "result", nil
	}
	resumed, err := Execute(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"reviewer", "writer", "reviewer", "writer", "synthesizer"}) || len(resumed.Results) != 6 {
		t.Fatalf("resumed calls=%v outcome=%+v", calls, resumed)
	}
}

func TestRetriesAndPersistenceFailure(t *testing.T) {
	options := testOptions()
	attempts := 0
	options.RunAgent = func(context.Context, string, string) (string, error) {
		attempts++
		if attempts == 1 {
			return "", errors.New("temporary failure")
		}
		return "result", nil
	}
	persistenceErr := errors.New("disk full")
	options.PersistResult = func(Result, []string, []string) error { return persistenceErr }
	_, err := Execute(context.Background(), options)
	if !errors.Is(err, persistenceErr) || attempts != 2 {
		t.Fatalf("error=%v attempts=%d", err, attempts)
	}
}

func TestCancellationStopsBeforeInvocation(t *testing.T) {
	options := testOptions()
	options.RunAgent = func(context.Context, string, string) (string, error) {
		t.Fatal("agent must not run after cancellation")
		return "", nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Execute(ctx, options); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
}

func TestCancellationDuringInvocationDoesNotPersist(t *testing.T) {
	options := testOptions()
	ctx, cancel := context.WithCancel(context.Background())
	options.RunAgent = func(context.Context, string, string) (string, error) {
		cancel()
		return "late result", nil
	}
	options.PersistResult = func(Result, []string, []string) error {
		t.Fatal("cancelled result must not be persisted")
		return nil
	}
	outcome, err := Execute(ctx, options)
	if !errors.Is(err, context.Canceled) || len(outcome.Results) != 0 {
		t.Fatalf("error=%v outcome=%+v", err, outcome)
	}
}

func TestRejectsOutOfOrderCheckpoint(t *testing.T) {
	options := testOptions()
	options.InitialResults = []Result{{Agent: "synthesizer", Content: "not yet"}}
	options.RunAgent = func(context.Context, string, string) (string, error) {
		t.Fatal("invalid checkpoint must not run an agent")
		return "", nil
	}
	if _, err := Execute(context.Background(), options); err == nil {
		t.Fatal("accepted out-of-order checkpoint")
	}
}

func TestParallelStageWaitsForBothResults(t *testing.T) {
	options := testOptions()
	options.Route = Route{
		Agents:   []string{"writer", "reviewer", "synthesizer"},
		Parallel: []string{"writer", "reviewer"},
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	options.RunAgent = func(ctx context.Context, agent, prompt string) (string, error) {
		if agent == "synthesizer" {
			if !strings.Contains(prompt, "writer=writer result") || !strings.Contains(prompt, "reviewer=reviewer result") {
				return "", errors.New("final prompt missing parallel result")
			}
			return "final", nil
		}
		started <- agent
		select {
		case <-release:
			return agent + " result", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := Execute(context.Background(), options)
		done <- err
	}()
	first, second := <-started, <-started
	if first == second {
		t.Fatalf("same agent started twice: %s", first)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
