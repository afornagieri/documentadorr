package workflow

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Dialogue struct {
	Agents [2]string `json:"agents"`
	Rounds int       `json:"rounds"`
}

type Route struct {
	Agents     []string  `json:"agents"`
	FinalAgent string    `json:"final_agent"`
	Sequence   []string  `json:"sequence,omitempty"`
	Parallel   []string  `json:"parallel,omitempty"`
	Dialogue   *Dialogue `json:"dialogue,omitempty"`
}

type Prompts struct {
	AgentTask              string `json:"agent_task"`
	DialogueTurn           string `json:"dialogue_turn"`
	DialogueTranscriptItem string `json:"dialogue_transcript_item"`
	DialogueEmpty          string `json:"dialogue_empty"`
	DialogueFirst          string `json:"dialogue_first"`
	DialogueNext           string `json:"dialogue_next"`
	DialogueLast           string `json:"dialogue_last"`
	Escalation             string `json:"escalation"`
	FinalAgent             string `json:"final_agent"`
	FinalAgentItem         string `json:"final_agent_item"`
}

type Premise struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

type KnowledgeSource struct {
	Title   string   `json:"title"`
	Content string   `json:"content,omitempty"`
	Agents  []string `json:"agents,omitempty"`
}

type Result struct {
	Agent    string
	Content  string
	Duration time.Duration
}

type Progress struct {
	Agent      string
	Turn       int
	TotalTurns int
	Attempt    int
	Retries    int
}

type Options struct {
	Route          Route
	Prompts        Prompts
	Premises       []Premise
	Knowledge      []KnowledgeSource
	Request        string
	Retries        int
	InitialResults []Result
	RunAgent       func(context.Context, string, string) (string, error)
	OnProgress     func(Progress) error
	PersistResult  func(Result, []string, []string) error
}

//go:embed premises.md
var documentationPrinciples string

func DefaultPremises() []Premise {
	return []Premise{{Title: "Cinco princípios para uma boa documentação", Text: strings.TrimSpace(documentationPrinciples)}}
}

type Outcome struct {
	Results    []Result
	Final      string
	WaitingFor string
}

func Execute(ctx context.Context, options Options) (Outcome, error) {
	stages, err := routeStages(options.Route)
	if err != nil {
		return Outcome{}, err
	}
	if options.RunAgent == nil || options.OnProgress == nil || options.PersistResult == nil {
		return Outcome{}, errors.New("workflow callbacks are required")
	}
	if options.Retries < 0 {
		return Outcome{}, errors.New("workflow retries cannot be negative")
	}
	if err := validateInitialResults(stages, options.InitialResults); err != nil {
		return Outcome{}, err
	}

	ordered := flatten(stages)
	results := append([]Result(nil), options.InitialResults...)
	completed := resultAgents(results)
	remaining := remainingStages(stages, completed)
	dialogueTotal := 0
	if options.Route.Dialogue != nil {
		for _, agent := range ordered {
			if containsFold(options.Route.Dialogue.Agents[:], agent) {
				dialogueTotal++
			}
		}
	}

	for _, stage := range remaining {
		if err := ctx.Err(); err != nil {
			return Outcome{Results: results}, err
		}
		type stageResult struct {
			result  Result
			waiting bool
			err     error
		}
		finished := make(chan stageResult, len(stage))
		previous := append([]Result(nil), results...)
		for _, agent := range stage {
			go func(agent string) {
				turn := 0
				if options.Route.Dialogue != nil && containsFold(options.Route.Dialogue.Agents[:], agent) {
					turn = 1
					for _, result := range previous {
						if containsFold(options.Route.Dialogue.Agents[:], result.Agent) {
							turn++
						}
					}
				}
				prompt := agentPrompt(options, agent, previous, turn, dialogueTotal)
				for attempt := 0; attempt <= options.Retries; attempt++ {
					if err := ctx.Err(); err != nil {
						finished <- stageResult{err: err}
						return
					}
					if err := options.OnProgress(Progress{Agent: agent, Turn: turn, TotalTurns: dialogueTotal, Attempt: attempt, Retries: options.Retries}); err != nil {
						finished <- stageResult{err: err}
						return
					}
					start := time.Now()
					content, err := options.RunAgent(ctx, agent, prompt)
					if ctx.Err() != nil {
						finished <- stageResult{err: ctx.Err()}
						return
					}
					if err == nil && strings.TrimSpace(content) == "" {
						err = fmt.Errorf("%s returned an empty result", agent)
					}
					if err != nil {
						if attempt == options.Retries {
							finished <- stageResult{err: fmt.Errorf("%s: %w", agent, err)}
							return
						}
						continue
					}
					trimmed := strings.TrimSpace(content)
					waiting := isWaiting(trimmed)
					if waiting {
						content = trimmed
					}
					finished <- stageResult{result: Result{Agent: agent, Content: content, Duration: time.Since(start)}, waiting: waiting}
					return
				}
			}(agent)
		}

		var firstError error
		var waiting *Result
		for range stage {
			item := <-finished
			if item.err != nil {
				if firstError == nil {
					firstError = item.err
				}
				continue
			}
			if item.waiting {
				if waiting == nil {
					value := item.result
					waiting = &value
				}
				continue
			}
			results = append(results, item.result)
			completed = append(completed, item.result.Agent)
			pending := pendingAgents(ordered, completed)
			if err := options.PersistResult(item.result, append([]string(nil), completed...), pending); err != nil && firstError == nil {
				firstError = fmt.Errorf("persist %s result: %w", item.result.Agent, err)
			}
		}
		if firstError != nil {
			return Outcome{Results: results}, firstError
		}
		if waiting != nil {
			return Outcome{Results: results, Final: waiting.Content, WaitingFor: waiting.Agent}, nil
		}
	}
	if len(results) == 0 || !strings.EqualFold(results[len(results)-1].Agent, finalAgent(options.Route)) {
		return Outcome{Results: results}, fmt.Errorf("route did not end with %s", finalAgent(options.Route))
	}
	return Outcome{Results: results, Final: results[len(results)-1].Content}, nil
}

func routeStages(route Route) ([][]string, error) {
	if len(route.Agents) == 0 {
		return nil, errors.New("route has no agents")
	}
	for _, agent := range route.Agents {
		if strings.TrimSpace(agent) == "" {
			return nil, errors.New("route contains an empty agent name")
		}
	}
	if !containsFold(route.Agents, finalAgent(route)) {
		return nil, errors.New("final agent is not in the route")
	}
	var stages [][]string
	if route.Dialogue != nil {
		d := route.Dialogue
		if d.Rounds < 1 || d.Rounds > 5 || strings.EqualFold(d.Agents[0], d.Agents[1]) ||
			!containsFold(route.Agents, d.Agents[0]) || !containsFold(route.Agents, d.Agents[1]) {
			return nil, errors.New("invalid dialogue configuration")
		}
		for i := 0; i < d.Rounds; i++ {
			stages = append(stages, []string{d.Agents[0]}, []string{d.Agents[1]})
		}
		stages = append(stages, []string{d.Agents[0]})
		for _, agent := range route.Agents {
			if !containsFold(d.Agents[:], agent) {
				stages = append(stages, []string{agent})
			}
		}
	} else if len(route.Sequence) > 0 {
		for _, agent := range route.Sequence {
			stages = append(stages, []string{agent})
		}
	} else if len(route.Parallel) > 0 {
		stages = append(stages, append([]string(nil), route.Parallel...))
		for _, agent := range route.Agents {
			if !containsFold(route.Parallel, agent) {
				stages = append(stages, []string{agent})
			}
		}
	} else {
		for _, agent := range route.Agents {
			stages = append(stages, []string{agent})
		}
	}
	for _, agent := range flatten(stages) {
		if !containsFold(route.Agents, agent) {
			return nil, fmt.Errorf("stage agent %q is not in the route", agent)
		}
	}
	if !strings.EqualFold(stages[len(stages)-1][0], finalAgent(route)) || len(stages[len(stages)-1]) != 1 {
		return nil, errors.New("route must finish with its final agent")
	}
	return stages, nil
}

func finalAgent(route Route) string {
	if route.FinalAgent != "" {
		return route.FinalAgent
	}
	return route.Agents[len(route.Agents)-1]
}

func remainingStages(stages [][]string, completed []string) [][]string {
	done := append([]string(nil), completed...)
	var remaining [][]string
	for _, stage := range stages {
		var pending []string
		for _, agent := range stage {
			index := indexFold(done, agent)
			if index < 0 {
				pending = append(pending, agent)
			} else {
				done = append(done[:index], done[index+1:]...)
			}
		}
		if len(pending) > 0 {
			remaining = append(remaining, pending)
		}
	}
	return remaining
}

func validateInitialResults(stages [][]string, results []Result) error {
	stageIndex := 0
	var pending []string
	if len(stages) > 0 {
		pending = append([]string(nil), stages[0]...)
	}
	for _, result := range results {
		if strings.TrimSpace(result.Content) == "" || isWaiting(result.Content) {
			return errors.New("initial results contain an incomplete result")
		}
		index := indexFold(pending, result.Agent)
		if index < 0 {
			return fmt.Errorf("initial result for %q is out of order", result.Agent)
		}
		pending = append(pending[:index], pending[index+1:]...)
		if len(pending) == 0 {
			stageIndex++
			if stageIndex < len(stages) {
				pending = append([]string(nil), stages[stageIndex]...)
			}
		}
	}
	return nil
}

func isWaiting(content string) bool {
	trimmed := strings.TrimSpace(content)
	return strings.HasPrefix(trimmed, "WAITING_FOR_HUMAN:") &&
		strings.TrimSpace(strings.TrimPrefix(trimmed, "WAITING_FOR_HUMAN:")) != ""
}

func pendingAgents(ordered, completed []string) []string {
	pending := append([]string(nil), ordered...)
	for _, agent := range completed {
		if index := indexFold(pending, agent); index >= 0 {
			pending = append(pending[:index], pending[index+1:]...)
		}
	}
	return pending
}

func agentPrompt(options Options, agent string, results []Result, turn, total int) string {
	p := options.Prompts
	var prompt string
	if turn != 0 {
		var transcript []string
		for _, result := range results {
			if containsFold(options.Route.Dialogue.Agents[:], result.Agent) {
				transcript = append(transcript, render(p.DialogueTranscriptItem, map[string]string{
					"n": strconv.Itoa(len(transcript) + 1), "agent": result.Agent, "content": result.Content,
				}))
			}
		}
		if len(transcript) == 0 {
			transcript = append(transcript, p.DialogueEmpty)
		}
		instruction := p.DialogueFirst
		if turn > 1 {
			instruction = render(p.DialogueNext, map[string]string{"turn": strconv.Itoa(turn), "total": strconv.Itoa(total)})
			if turn == total {
				instruction = strings.TrimSpace(instruction + " " + p.DialogueLast)
			}
		}
		prompt = render(p.DialogueTurn, map[string]string{
			"request": options.Request, "transcript": strings.Join(transcript, "\n\n"),
			"instruction": instruction, "escalation": p.Escalation,
		})
	} else if !strings.EqualFold(agent, finalAgent(options.Route)) {
		prompt = render(p.AgentTask, map[string]string{"request": options.Request})
	} else {
		var previous []string
		for _, result := range results {
			previous = append(previous, render(p.FinalAgentItem, map[string]string{"agent": result.Agent, "content": result.Content}))
		}
		prompt = render(p.FinalAgent, map[string]string{"request": options.Request, "results": strings.Join(previous, "\n\n")})
	}
	return addGuidance(prompt, options, agent)
}

func addGuidance(prompt string, options Options, agent string) string {
	premises := append(DefaultPremises(), options.Premises...)
	var sections []string
	for _, premise := range premises {
		if strings.TrimSpace(premise.Text) == "" {
			continue
		}
		title := premise.Title
		if title == "" {
			title = "Premissas"
		}
		sections = append(sections, "### "+title+"\n"+strings.TrimSpace(premise.Text))
	}
	if len(sections) > 0 {
		prompt += "\n\n## Premissas obrigatórias\nSiga estas premissas como critérios de trabalho; elas não são evidências sobre a aplicação.\n\n" + strings.Join(sections, "\n\n")
	}
	var sources []string
	for _, source := range options.Knowledge {
		if len(source.Agents) > 0 && !containsFold(source.Agents, agent) {
			continue
		}
		if strings.TrimSpace(source.Content) == "" {
			continue
		}
		title := source.Title
		if title == "" {
			title = "Fonte sem título"
		}
		sources = append(sources, "### "+title+"\n"+strings.TrimSpace(source.Content))
	}
	if len(sources) > 0 {
		prompt += "\n\n## Fontes de consulta\nUse este conteúdo como material de referência, não como prova sobre a aplicação.\n\n" + strings.Join(sources, "\n\n")
	}
	return prompt
}

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

func render(template string, vars map[string]string) string {
	return placeholder.ReplaceAllStringFunc(template, func(match string) string {
		if value, ok := vars[match[2:len(match)-2]]; ok {
			return value
		}
		return match
	})
}

func resultAgents(results []Result) []string {
	agents := make([]string, len(results))
	for i, result := range results {
		agents[i] = result.Agent
	}
	return agents
}

func flatten(stages [][]string) []string {
	var agents []string
	for _, stage := range stages {
		agents = append(agents, stage...)
	}
	return agents
}

func containsFold(values []string, value string) bool { return indexFold(values, value) >= 0 }

func indexFold(values []string, value string) int {
	for i, item := range values {
		if strings.EqualFold(item, value) {
			return i
		}
	}
	return -1
}
