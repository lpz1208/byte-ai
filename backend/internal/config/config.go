package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ModelOverride allows per-stage model configuration overrides.
type ModelOverride struct {
	MaxTokens   int     `yaml:"max_tokens"`
	Temperature float64 `yaml:"temperature"`
	Model       string  `yaml:"model"`
}

// Config represents the application configuration.
type Config struct {
	Server         ServerConfig               `yaml:"server"`
	Model          ModelConfig                `yaml:"model"`
	ModelOverrides map[string]*ModelOverride  `yaml:"model_overrides"`
	Storage        StorageConfig              `yaml:"storage"`
	Workspace      WorkspaceConfig            `yaml:"workspace"`
	Pipeline       PipelineConfig             `yaml:"pipeline"`
	FixLoop        FixLoopConfig              `yaml:"fix_loop"`
	Context        ContextConfig              `yaml:"context"`
	Permission     PermissionConfig           `yaml:"permission"`
	Style          StyleConfig                `yaml:"style"`
	Preference     PreferenceConfig           `yaml:"preference"`
	Adaptive       AdaptiveConfig             `yaml:"adaptive"`
	Skill          SkillConfig                `yaml:"skill"`
	Logging        LoggingConfig              `yaml:"logging"`
}

// ContextConfig controls context window and content size limits for LLM calls.
type ContextConfig struct {
	LogPreviewMax   int                `yaml:"log_preview_max"`
	ContentMax      int                `yaml:"content_max"`
	FileTreeMax     int                `yaml:"file_tree_max"`
	LLMResponseMax  int                `yaml:"llm_response_max"`
	TestOutputMax   int                `yaml:"test_output_max"`
	SingleFileMax   int                `yaml:"single_file_max"`
	KeyFilesBudget  int                `yaml:"key_files_budget"`
	ProjectBudget   int                `yaml:"project_budget"`
	StyleMax        int                `yaml:"style_max"`
	DeployDescMax   int                `yaml:"deploy_desc_max"`
	ReviewStringMax int                `yaml:"review_string_max"`
	Compaction      CompactionConfig   `yaml:"compaction"`
}

// CompactionConfig controls automatic context compaction when approaching token limits.
type CompactionConfig struct {
	Enabled              bool `yaml:"enabled"`
	Auto                 bool `yaml:"auto"`
	Buffer               int  `yaml:"buffer"`
	ContextWindowOverride int  `yaml:"context_window_override"`
	TailStages           int  `yaml:"tail_stages"`
	// PreserveRecentTokens is the token budget for the tail (preserved) section.
	// When set, overrides the default calculation of min(8000, max(2000, usable*0.25)).
	PreserveRecentTokens int `yaml:"preserve_recent_tokens"`
	// PruneToolOutputs enables pruning of large tool output strings from old stage data.
	PruneToolOutputs bool `yaml:"prune_tool_outputs"`
	// PruneProtectTokens is the amount of recent content to protect from pruning.
	PruneProtectTokens int `yaml:"prune_protect_tokens"`
}

// PermissionConfig controls interactive permission prompting.
type PermissionConfig struct {
	Enabled bool `yaml:"enabled"`
	Timeout int  `yaml:"timeout"`
}

// ModelConfigForStage returns the effective model config for a given stage name.
func (c *Config) ModelConfigForStage(stageName string) (model string, maxTokens int, temperature float64) {
	model = c.Model.Model
	maxTokens = c.Model.MaxTokens
	temperature = c.Model.Temperature

	if override, ok := c.ModelOverrides[stageName]; ok {
		if override.Model != "" {
			model = override.Model
		}
		if override.MaxTokens > 0 {
			maxTokens = override.MaxTokens
		}
		temperature = override.Temperature
	}
	return
}

// ServerConfig represents HTTP server configuration.
type ServerConfig struct {
	Addr           string   `yaml:"addr"`
	ReadTimeout    int      `yaml:"read_timeout"`
	WriteTimeout   int      `yaml:"write_timeout"`
	AllowedOrigins []string `yaml:"allowed_origins"`
}

// ModelConfig represents AI model configuration.
type ModelConfig struct {
	Provider    string  `yaml:"provider"`
	APIKey      string  `yaml:"api_key"`
	BaseURL     string  `yaml:"base_url"`
	Model       string  `yaml:"model"`
	MaxTokens   int     `yaml:"max_tokens"`
	Temperature float64 `yaml:"temperature"`
	// RequestTimeout is the overall HTTP timeout for one LLM call, in seconds.
	// 0 uses the client default. Raise it for large code-generation requests.
	RequestTimeout int `yaml:"request_timeout"`
	// HeaderTimeout is how long to wait for the server to start responding
	// (response headers), in seconds. 0 uses the client default. This must be
	// generous for reasoning models / non-streaming calls, which only emit
	// headers after the full response is ready.
	HeaderTimeout int `yaml:"header_timeout"`
}

// StorageConfig represents storage configuration.
type StorageConfig struct {
	PipelineDir string `yaml:"pipeline_dir"`
	SessionDir  string `yaml:"session_dir"`
	KnowledgeDB string `yaml:"knowledge_db"`
	SandboxDir  string `yaml:"sandbox_dir"`
}

// WorkspaceConfig represents workspace configuration.
type WorkspaceConfig struct {
	Root      string   `yaml:"root"`
	MaxFiles  int      `yaml:"max_files"`
	AllowList []string `yaml:"allow_list"`
	DenyList  []string `yaml:"deny_list"`
}

// PipelineConfig represents pipeline configuration.
type PipelineConfig struct {
	Stages             []string `yaml:"stages"`
	MaxIterations      int      `yaml:"max_iterations"`
	EnableFixLoop      bool     `yaml:"enable_fix_loop"`
	EnableIntervention bool     `yaml:"enable_intervention"`
	UseAgent           bool     `yaml:"use_agent"`
	AgentMaxSteps      int      `yaml:"agent_max_steps"` // ReAct Agent 最大步骤数, 默认 30
}

// FixLoopConfig controls the automatic fix-loop behavior when code generation fails.
type FixLoopConfig struct {
	Enabled       bool `yaml:"enabled"`
	MaxIterations int  `yaml:"max_iterations"`
}

// StyleConfig controls code style enforcement.
type StyleConfig struct {
	Enabled  bool `yaml:"enabled"`
	MaxFiles int  `yaml:"max_files"`
}

// PreferenceConfig controls user preference loading.
type PreferenceConfig struct {
	Enabled  bool   `yaml:"enabled"`
	FilePath string `yaml:"file_path"`
}

// AdaptiveConfig controls adaptive pipeline behavior.
type AdaptiveConfig struct {
	Enabled bool `yaml:"enabled"`
}

// SkillConfig configures skill loading.
type SkillConfig struct {
	Dir       string `yaml:"dir"`
	HotReload bool   `yaml:"hot_reload"`
}

// LoggingConfig configures logging output.
type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
	Output string `yaml:"output"`
}

// Default returns default configuration.
func Default() *Config {
	homeDir, _ := os.UserHomeDir()
	return &Config{
		Server: ServerConfig{
			Addr:           ":8080",
			ReadTimeout:    30,
			WriteTimeout:   30,
			AllowedOrigins: []string{"http://localhost:5173"},
		},
		Model: ModelConfig{
			Provider:    "doubao",
			APIKey:      os.Getenv("DOUBAO_API_KEY"),
			BaseURL:     "https://ark.cn-beijing.volces.com/api/v3",
			Model:       os.Getenv("DOUBAO_MODEL"),
			MaxTokens:   8000,
			Temperature: 0.2,
		},
		Storage: StorageConfig{
			PipelineDir: filepath.Join(homeDir, ".super-individual", "pipelines"),
			SessionDir:  filepath.Join(homeDir, ".super-individual", "sessions"),
			KnowledgeDB: filepath.Join(homeDir, ".super-individual", "knowledge.db"),
			SandboxDir:  filepath.Join(homeDir, ".super-individual", "sandboxes"),
		},
		Workspace: WorkspaceConfig{
			Root:      "./workspace/conduit",
			MaxFiles:  200,
			AllowList: []string{".go", ".js", ".jsx", ".ts", ".tsx", ".vue", ".sql"},
			DenyList:  []string{"node_modules", ".git", "dist", "build"},
		},
		Pipeline: PipelineConfig{
			Stages: []string{
				"clarify",
				"design",
				"plan",
				"locate",
				"generate",
				"develop",
				"test",
				"review",
				"deploy",
				"knowledge",
			},
			MaxIterations:      3,
			EnableFixLoop:      true,
			EnableIntervention: true,
			UseAgent:           false,
			AgentMaxSteps:      30,
		},
		FixLoop: FixLoopConfig{
			Enabled:       true,
			MaxIterations: 3,
		},
		Context: ContextConfig{
			LogPreviewMax:   200,
			ContentMax:      4000,
			FileTreeMax:     4096,
			LLMResponseMax:  32000,
			TestOutputMax:   4000,
			SingleFileMax:   20480,
			KeyFilesBudget:  30720,
			ProjectBudget:   102400,
			StyleMax:        8192,
			DeployDescMax:   4000,
			ReviewStringMax: 6000,
			Compaction: CompactionConfig{
				Enabled:               true,
				Auto:                  true,
				Buffer:                2000,
				ContextWindowOverride: 0,
				TailStages:            2,
				PreserveRecentTokens: 8000,
				PruneToolOutputs:     true,
				PruneProtectTokens:   40000,
			},
		},
		Permission: PermissionConfig{
			Enabled: true,
			Timeout: 60,
		},
		Style: StyleConfig{
			Enabled:  true,
			MaxFiles: 50,
		},
		Preference: PreferenceConfig{
			Enabled:  true,
			FilePath: "./preferences.yaml",
		},
		Adaptive: AdaptiveConfig{
			Enabled: true,
		},
		Skill: SkillConfig{
			Dir:       "./skills",
			HotReload: true,
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "json",
			Output: "stdout",
		},
	}
}

// Load loads configuration from a YAML file, then applies environment variable overrides.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	cfg := Default()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	// Environment variables take precedence over YAML values.
	cfg.applyEnvOverrides()

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return cfg, nil
}

// applyEnvOverrides lets environment variables override YAML and default values.
func (c *Config) applyEnvOverrides() {
	if v := os.Getenv("DOUBAO_API_KEY"); v != "" {
		c.Model.APIKey = v
	}
	if v := os.Getenv("DOUBAO_MODEL"); v != "" {
		c.Model.Model = v
	}
}

// Validate checks the configuration for required fields and sensible values.
func (c *Config) Validate() error {
	// Model configuration is critical
	if c.Model.APIKey == "" {
		return fmt.Errorf("model.api_key (or DOUBAO_API_KEY env) is required")
	}
	if c.Model.Model == "" {
		return fmt.Errorf("model.model (or DOUBAO_MODEL env) is required")
	}
	if c.Model.BaseURL == "" {
		return fmt.Errorf("model.base_url must not be empty")
	}
	if c.Model.MaxTokens <= 0 {
		return fmt.Errorf("model.max_tokens must be positive")
	}
	if c.Model.Temperature < 0 || c.Model.Temperature > 2 {
		return fmt.Errorf("model.temperature must be between 0 and 2")
	}

	// Server
	if c.Server.Addr == "" {
		return fmt.Errorf("server.addr must not be empty")
	}

	// Pipeline stages
	if len(c.Pipeline.Stages) == 0 {
		return fmt.Errorf("pipeline.stages must contain at least one stage")
	}

	// FixLoop
	if c.FixLoop.Enabled && c.FixLoop.MaxIterations <= 0 {
		return fmt.Errorf("fix_loop.max_iterations must be positive when fix_loop is enabled")
	}

	// Style
	if c.Style.Enabled && c.Style.MaxFiles <= 0 {
		return fmt.Errorf("style.max_files must be positive when style is enabled")
	}

	// Preference file path (warn-level, not fatal, if enabled but empty)
	if c.Preference.Enabled && c.Preference.FilePath == "" {
		return fmt.Errorf("preference.file_path must be set when preference is enabled")
	}

	// Skill directory
	if c.Skill.Dir == "" {
		return fmt.Errorf("skill.dir must not be empty")
	}

	// Logging
	validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLevels[strings.ToLower(c.Logging.Level)] {
		return fmt.Errorf("logging.level must be one of debug, info, warn, error")
	}
	validFormats := map[string]bool{"json": true, "text": true}
	if !validFormats[strings.ToLower(c.Logging.Format)] {
		return fmt.Errorf("logging.format must be json or text")
	}

	return nil
}
