package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/afornagieri/documentadorr/internal/workflow"
)

type Agent struct {
	ProfileFile string `json:"profile_file"`
	CLIName     string `json:"cli_name"`
}

type Route struct {
	workflow.Route
	IntentPatterns []string `json:"intent_patterns,omitempty"`
	Priority       int      `json:"priority,omitempty"`
}

type KnowledgeFile struct {
	Title   string   `json:"title"`
	Path    string   `json:"file"`
	Content string   `json:"-"`
	Agents  []string `json:"agents,omitempty"`
}

type CopilotCLI struct {
	Executable     string `json:"executable,omitempty"`
	Model          string `json:"model,omitempty"`
	AgentDirectory string `json:"agent_directory"`
	AppDirectory   string `json:"app_directory,omitempty"`
}

type Config struct {
	CopilotCLI   CopilotCLI         `json:"copilot_cli"`
	DefaultRoute string             `json:"default_route"`
	Agents       map[string]Agent   `json:"agents"`
	Routes       map[string]Route   `json:"routes"`
	Prompts      workflow.Prompts   `json:"prompts"`
	Premises     []workflow.Premise `json:"premises,omitempty"`
	Knowledge    []KnowledgeFile    `json:"knowledge,omitempty"`
	Retries      int                `json:"retries"`
	root         string
}

func LoadConfig(filename string) (Config, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", filename, err)
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", filename, err)
	}
	absolute, err := filepath.Abs(filename)
	if err != nil {
		return Config{}, fmt.Errorf("resolve config path: %w", err)
	}
	config.root = filepath.Dir(absolute)
	if err := config.loadFiles(); err != nil {
		return Config{}, err
	}
	agentDirectory, err := config.resolve(config.CopilotCLI.AgentDirectory)
	if err != nil {
		return Config{}, fmt.Errorf("Copilot CLI agent_directory: %w", err)
	}
	if info, err := os.Stat(filepath.Join(agentDirectory, ".github", "agents")); err != nil || !info.IsDir() {
		return Config{}, fmt.Errorf("Copilot CLI agent_directory must contain a .github/agents directory")
	}
	config.CopilotCLI.AgentDirectory = agentDirectory
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c *Config) loadFiles() error {
	for name, agent := range c.Agents {
		path, err := c.resolve(agent.ProfileFile)
		if err != nil {
			return fmt.Errorf("agent %s profile: %w", name, err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read profile for %s: %w", name, err)
		}
		if strings.TrimSpace(string(content)) == "" {
			return fmt.Errorf("profile for %s is empty", name)
		}
		c.Agents[name] = agent
	}
	for i, source := range c.Knowledge {
		path, err := c.resolve(source.Path)
		if err != nil {
			return fmt.Errorf("knowledge source %q: %w", source.Title, err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read knowledge source %q: %w", source.Title, err)
		}
		c.Knowledge[i].Content = string(content)
	}
	return nil
}

func (c Config) resolve(filename string) (string, error) {
	if filename == "" || filepath.IsAbs(filename) {
		return "", fmt.Errorf("path must be a non-empty relative path")
	}
	root := filepath.Clean(c.root)
	path := filepath.Join(root, filepath.Clean(filename))
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes config directory")
	}
	return path, nil
}

func (c Config) Validate() error {
	if c.CopilotCLI.Executable == "" {
		c.CopilotCLI.Executable = "copilot"
	}
	if c.Retries < 0 {
		return fmt.Errorf("retries cannot be negative")
	}
	if _, ok := c.Routes[c.DefaultRoute]; !ok {
		return fmt.Errorf("default route %q is not defined", c.DefaultRoute)
	}
	if len(c.Agents) == 0 {
		return fmt.Errorf("at least one agent must be configured")
	}
	for name, agent := range c.Agents {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(agent.CLIName) == "" {
			return fmt.Errorf("agent %q has an empty name or Copilot CLI agent name", name)
		}
	}
	for name, route := range c.Routes {
		if len(route.Agents) == 0 {
			return fmt.Errorf("route %q has no agents", name)
		}
		for _, agent := range route.Agents {
			if _, ok := c.agent(agent); !ok {
				return fmt.Errorf("route %q references unknown agent %q", name, agent)
			}
		}
		for _, pattern := range route.IntentPatterns {
			if _, err := regexp.Compile("(?i)" + pattern); err != nil {
				return fmt.Errorf("route %q has invalid intent pattern %q: %w", name, pattern, err)
			}
		}
	}
	for _, source := range c.Knowledge {
		for _, name := range source.Agents {
			if _, ok := c.agent(name); !ok {
				return fmt.Errorf("knowledge source %q targets unknown agent %q", source.Title, name)
			}
		}
	}
	return nil
}

func (c Config) SelectRoute(request string) string {
	names := make([]string, 0, len(c.Routes))
	for name := range c.Routes {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		left, right := c.Routes[names[i]], c.Routes[names[j]]
		if left.Priority == right.Priority {
			return names[i] < names[j]
		}
		return left.Priority > right.Priority
	})
	for _, name := range names {
		route := c.Routes[name]
		for _, pattern := range route.IntentPatterns {
			if regexp.MustCompile("(?i)" + pattern).MatchString(request) {
				return name
			}
		}
	}
	return c.DefaultRoute
}

func (c Config) WorkflowRoute(name string) (workflow.Route, error) {
	route, ok := c.Routes[name]
	if !ok {
		return workflow.Route{}, fmt.Errorf("unknown route %q", name)
	}
	return route.Route, nil
}

func (c Config) AgentProfile(name string) (Agent, bool) {
	return c.agent(name)
}

func (c Config) agent(name string) (Agent, bool) {
	for key, agent := range c.Agents {
		if strings.EqualFold(key, name) {
			return agent, true
		}
	}
	return Agent{}, false
}

func (c Config) KnowledgeSources() []workflow.KnowledgeSource {
	sources := make([]workflow.KnowledgeSource, 0, len(c.Knowledge))
	for _, source := range c.Knowledge {
		sources = append(sources, workflow.KnowledgeSource{
			Title: source.Title, Content: source.Content, Agents: source.Agents,
		})
	}
	return sources
}
