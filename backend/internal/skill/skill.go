package skill

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"text/template"

	"gopkg.in/yaml.v3"
)

// templateFuncs provides custom functions available in YAML skill templates.
var templateFuncs = template.FuncMap{
	"add": func(a, b int) int { return a + b },
	"join": func(v interface{}, sep string) string {
		switch s := v.(type) {
		case []string:
			return strings.Join(s, sep)
		case []interface{}:
			strs := make([]string, 0, len(s))
			for _, item := range s {
				strs = append(strs, fmt.Sprintf("%v", item))
			}
			return strings.Join(strs, sep)
		default:
			return fmt.Sprintf("%v", v)
		}
	},
	"fileExtension": func(path string) string {
		if idx := strings.LastIndex(path, "."); idx >= 0 {
			ext := path[idx+1:]
			switch ext {
			case "go":
				return "go"
			case "js", "jsx":
				return "javascript"
			case "ts", "tsx":
				return "typescript"
			case "py":
				return "python"
			case "sql":
				return "sql"
			case "yaml", "yml":
				return "yaml"
			default:
				return ext
			}
		}
		return ""
	},
}

// StageMetaConfig holds stage ordering and filtering metadata from YAML.
type StageMetaConfig struct {
	Order        int      `yaml:"order"`
	Phase        string   `yaml:"phase"`
	Complexities []string `yaml:"complexities"` // empty = all complexities
}

// Skill defines the behavior of a pipeline stage via declarative YAML.
type Skill struct {
	Name         string        `yaml:"name"`
	Label        string        `yaml:"label"`
	Description  string        `yaml:"description"`
	Type         string        `yaml:"type"`
	SystemPrompt string        `yaml:"system_prompt"`
	UserPrompt   string        `yaml:"user_prompt"`
	ResumePrompt string        `yaml:"resume_prompt"`
	OutputSchema *OutputSchema `yaml:"output_schema"`
	Intervention *Intervention `yaml:"intervention"`

	// Stage metadata for ordering and complexity filtering.
	StageMeta *StageMetaConfig `yaml:"stage"`

	// AgentPrompt is an optional additional prompt for agent/tool-calling mode.
	AgentPrompt string `yaml:"agent_prompt"`

	// Compiled templates (not from YAML).
	systemTpl *template.Template
	userTpl   *template.Template
	resumeTpl *template.Template
	agentTpl  *template.Template
}

// OutputSchema describes the expected JSON output from the LLM.
type OutputSchema struct {
	Type   string        `yaml:"type"`
	Fields []FieldSchema `yaml:"fields"`
}

// FieldSchema describes a single field in the output.
type FieldSchema struct {
	Name     string   `yaml:"name"`
	Type     string   `yaml:"type"`
	Required bool     `yaml:"required"`
	Values   []string `yaml:"values"`
	Default  string   `yaml:"default"`
}

// Intervention defines human-in-the-loop behavior.
type Intervention struct {
	Message string `yaml:"message"`
}

// Registry holds loaded skills, keyed by name.
type Registry struct {
	mu       sync.RWMutex
	skills   map[string]*Skill
	patterns map[string]*PatternSkill
}

// NewRegistry creates an empty skill registry.
func NewRegistry() *Registry {
	return &Registry{
		skills:   make(map[string]*Skill),
		patterns: make(map[string]*PatternSkill),
	}
}

// Load reads all YAML files from dir and registers them.
func Load(dir string) (*Registry, error) {
	r := NewRegistry()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("skill: read dir %s: %w", dir, err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			if entry.Name() == "patterns" {
				if err := r.loadPatternDir(filepath.Join(dir, entry.Name())); err != nil {
					return nil, err
				}
			}
			continue
		}
		ext := filepath.Ext(entry.Name())
		if ext != ".yaml" && ext != ".yml" {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		if err := r.loadFile(path); err != nil {
			return nil, fmt.Errorf("skill: load %s: %w", path, err)
		}
	}

	return r, nil
}

// PatternSkill describes a reusable requirement pattern that can guide
// downstream stages without changing orchestrator code.
type PatternSkill struct {
	Name              string   `yaml:"name" json:"name"`
	Label             string   `yaml:"label" json:"label"`
	Description       string   `yaml:"description" json:"description"`
	Keywords          []string `yaml:"keywords" json:"keywords"`
	Complexities      []string `yaml:"complexities" json:"complexities"`
	AffectedStages    []string `yaml:"affected_stages" json:"affected_stages"`
	ContextStrategy   string   `yaml:"context_strategy" json:"context_strategy"`
	GenerationPolicy  string   `yaml:"generation_policy" json:"generation_policy"`
	TestingPolicy     string   `yaml:"testing_policy" json:"testing_policy"`
	RequiredArtifacts []string `yaml:"required_artifacts" json:"required_artifacts"`
	SourcePath        string   `yaml:"-" json:"source_path,omitempty"`
}

func (r *Registry) loadPatternDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("skill: read pattern dir %s: %w", dir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := filepath.Ext(entry.Name())
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := r.loadPatternFile(path); err != nil {
			return fmt.Errorf("skill: load pattern %s: %w", path, err)
		}
	}
	return nil
}

func (r *Registry) loadPatternFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var p PatternSkill
	if err := yaml.Unmarshal(data, &p); err != nil {
		return fmt.Errorf("parse pattern yaml: %w", err)
	}
	if p.Name == "" {
		p.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if p.Label == "" {
		p.Label = p.Name
	}
	p.SourcePath = path

	r.mu.Lock()
	r.patterns[p.Name] = &p
	r.mu.Unlock()
	return nil
}

func (r *Registry) loadFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var s Skill
	if err := yaml.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("parse yaml: %w", err)
	}

	// Compile templates.
	s.systemTpl, err = template.New(s.Name + "_system").Funcs(templateFuncs).Parse(s.SystemPrompt)
	if err != nil {
		return fmt.Errorf("parse system_prompt template: %w", err)
	}

	if s.UserPrompt != "" {
		s.userTpl, err = template.New(s.Name + "_user").Funcs(templateFuncs).Parse(s.UserPrompt)
		if err != nil {
			return fmt.Errorf("parse user_prompt template: %w", err)
		}
	}

	if s.ResumePrompt != "" {
		s.resumeTpl, err = template.New(s.Name + "_resume").Funcs(templateFuncs).Parse(s.ResumePrompt)
		if err != nil {
			return fmt.Errorf("parse resume_prompt template: %w", err)
		}
	}

	if s.AgentPrompt != "" {
		s.agentTpl, err = template.New(s.Name + "_agent").Funcs(templateFuncs).Parse(s.AgentPrompt)
		if err != nil {
			return fmt.Errorf("parse agent_prompt template: %w", err)
		}
	}

	r.mu.Lock()
	r.skills[s.Name] = &s
	r.mu.Unlock()
	return nil
}

// Get returns a skill by name.
func (r *Registry) Get(name string) (*Skill, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.skills[name]
	return s, ok
}

// List returns all loaded skills.
func (r *Registry) List() []*Skill {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Skill, 0, len(r.skills))
	for _, s := range r.skills {
		out = append(out, s)
	}
	return out
}

// ListPatterns returns all pattern skills.
func (r *Registry) ListPatterns() []*PatternSkill {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*PatternSkill, 0, len(r.patterns))
	for _, p := range r.patterns {
		out = append(out, p)
	}
	return out
}

// MatchPatterns returns pattern skills whose keywords or complexity match.
func (r *Registry) MatchPatterns(text, complexity string) []*PatternSkill {
	r.mu.RLock()
	defer r.mu.RUnlock()
	lowerText := strings.ToLower(text)
	lowerComplexity := strings.ToLower(complexity)
	var out []*PatternSkill
	for _, p := range r.patterns {
		score := 0
		for _, kw := range p.Keywords {
			kw = strings.ToLower(strings.TrimSpace(kw))
			if kw != "" && strings.Contains(lowerText, kw) {
				score += 2
			}
		}
		for _, c := range p.Complexities {
			if strings.EqualFold(strings.TrimSpace(c), lowerComplexity) {
				score++
			}
		}
		if score > 0 {
			out = append(out, p)
		}
	}
	return out
}

// OrderedStageNames returns stage names sorted by their StageMeta.Order field.
// Only skills with a StageMeta are included.
func (r *Registry) OrderedStageNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	type ordered struct {
		name  string
		order int
	}
	var items []ordered
	for _, s := range r.skills {
		if s.StageMeta != nil {
			items = append(items, ordered{name: s.Name, order: s.StageMeta.Order})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].order != items[j].order {
			return items[i].order < items[j].order
		}
		return items[i].name < items[j].name
	})
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.name
	}
	return names
}

// StageNamesForComplexity returns ordered stage names filtered by complexity.
// Skills with an empty Complexities list are included for all complexity levels.
func (r *Registry) StageNamesForComplexity(complexity string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	lowerComplex := strings.ToLower(complexity)

	type ordered struct {
		name  string
		order int
	}
	var items []ordered
	for _, s := range r.skills {
		if s.StageMeta == nil {
			continue
		}
		if len(s.StageMeta.Complexities) == 0 {
			items = append(items, ordered{name: s.Name, order: s.StageMeta.Order})
			continue
		}
		for _, c := range s.StageMeta.Complexities {
			if strings.EqualFold(c, lowerComplex) {
				items = append(items, ordered{name: s.Name, order: s.StageMeta.Order})
				break
			}
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].order != items[j].order {
			return items[i].order < items[j].order
		}
		return items[i].name < items[j].name
	})
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.name
	}
	return names
}

// PatternContext renders matched patterns into compact prompt context.
func PatternContext(patterns []*PatternSkill) string {
	if len(patterns) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, p := range patterns {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", p.Label, p.Description))
		if p.ContextStrategy != "" {
			sb.WriteString(fmt.Sprintf("  Context: %s\n", p.ContextStrategy))
		}
		if p.GenerationPolicy != "" {
			sb.WriteString(fmt.Sprintf("  Generation: %s\n", p.GenerationPolicy))
		}
		if p.TestingPolicy != "" {
			sb.WriteString(fmt.Sprintf("  Testing: %s\n", p.TestingPolicy))
		}
	}
	return strings.TrimSpace(sb.String())
}

// RenderSystemPrompt renders the system prompt template with data.
func (s *Skill) RenderSystemPrompt(data map[string]any) (string, error) {
	return renderTemplate(s.systemTpl, data)
}

// RenderUserPrompt renders the user prompt template with data.
func (s *Skill) RenderUserPrompt(data map[string]any) (string, error) {
	if s.userTpl == nil {
		return "", nil
	}
	return renderTemplate(s.userTpl, data)
}

// RenderResumePrompt renders the resume prompt template with data.
func (s *Skill) RenderResumePrompt(data map[string]any) (string, error) {
	if s.resumeTpl == nil {
		return "", nil
	}
	return renderTemplate(s.resumeTpl, data)
}

// RenderAgentPrompt renders the agent prompt template with data.
func (s *Skill) RenderAgentPrompt(data map[string]any) (string, error) {
	if s.agentTpl == nil {
		return "", nil
	}
	return renderTemplate(s.agentTpl, data)
}

func renderTemplate(tpl *template.Template, data map[string]any) (string, error) {
	if tpl == nil {
		return "", nil
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
