package skill

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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

	// Compiled templates (not from YAML).
	systemTpl *template.Template
	userTpl   *template.Template
	resumeTpl *template.Template
}

// OutputSchema describes the expected JSON output from the LLM.
type OutputSchema struct {
	Type   string       `yaml:"type"`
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
	mu     sync.RWMutex
	skills map[string]*Skill
}

// NewRegistry creates an empty skill registry.
func NewRegistry() *Registry {
	return &Registry{skills: make(map[string]*Skill)}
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
