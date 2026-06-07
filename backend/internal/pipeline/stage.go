package pipeline

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/workspace"
)

// StageType represents the category of a pipeline stage.
type StageType string

const (
	StageTypeCoordinate StageType = "coordinate"
	StageTypeClarify    StageType = "clarify"
	StageTypeDesign     StageType = "design"
	StageTypePlan       StageType = "plan"
	StageTypeLocate     StageType = "locate"
	StageTypeGenerate   StageType = "generate"
	StageTypeDevelop    StageType = "develop"
	StageTypeTest       StageType = "test"
	StageTypeReview     StageType = "review"
	StageTypeDeploy     StageType = "deploy"
	StageTypeKnowledge  StageType = "knowledge"
)

// StageMeta holds metadata about a pipeline stage.
type StageMeta struct {
	Name  string    `json:"name"`
	Label string    `json:"label"`
	Type  StageType `json:"type"`
}

// defaultStageMetas defines all available stages in canonical order.
var defaultStageMetas = []StageMeta{
	{Name: "coordinate", Label: "Workspace Coordinate", Type: StageTypeCoordinate},
	{Name: "clarify", Label: "Clarify Requirements", Type: StageTypeClarify},
	{Name: "design", Label: "Architecture Design", Type: StageTypeDesign},
	{Name: "plan", Label: "Implementation Plan", Type: StageTypePlan},
	{Name: "locate", Label: "Locate Files", Type: StageTypeLocate},
	{Name: "generate", Label: "Generate Code", Type: StageTypeGenerate},
	{Name: "develop", Label: "Develop & Integrate", Type: StageTypeDevelop},
	{Name: "test", Label: "Run Tests", Type: StageTypeTest},
	{Name: "review", Label: "Code Review", Type: StageTypeReview},
	{Name: "deploy", Label: "Deploy", Type: StageTypeDeploy},
	{Name: "knowledge", Label: "Knowledge Capture", Type: StageTypeKnowledge},
}

// StageInput is the input passed to a stage's Process method.
type StageInput struct {
	UserInput        string                 `json:"user_input"`
	StageData        map[string]interface{} `json:"stage_data"`
	WorkingDir       string                 `json:"working_dir"`
	HumanInputs      map[string]string      `json:"human_inputs"`
	Workspace        *workspace.Workspace   `json:"-"`
	WorkspaceContext string                 `json:"workspace_context"`

	// StreamCallback, if non-nil, is called by streaming-capable stages to emit
	// incremental text output. The orchestrator wires this to the event bus.
	StreamCallback func(chunk string)

	// PermHandler, if non-nil, enables interactive permission checks in tools.
	// When nil, all file operations proceed without prompts (backward compatible).
	PermHandler *permission.Handler `json:"-"`

	// PipelineID is the unique identifier of the current pipeline execution.
	// Used by tools to associate permission requests with a pipeline for cascade support.
	PipelineID string `json:"pipeline_id"`

	// UseAgent indicates whether the generate stage is using ReAct Agent mode.
	// Downstream stages (e.g., develop) can use this to adjust behavior:
	// in Agent mode, files are already written by tools so develop only needs
	// to format; in Standard mode, develop must write generated_files to disk.
	UseAgent bool `json:"use_agent"`
}

// TestResults holds the outcome of running tests.
type TestResults struct {
	Total      int     `json:"total"`
	Passed     int     `json:"passed"`
	Failed     int     `json:"failed"`
	Output     string  `json:"output"`
	Coverage   float32 `json:"coverage"`
	LintPassed bool    `json:"lint_passed"`
	LintOutput string  `json:"lint_output"`
}

// StageOutput is the result produced by a stage's Process method.
type StageOutput struct {
	Result              string                 `json:"result"`
	Data                map[string]interface{} `json:"data,omitempty"`
	Confidence          float32                `json:"confidence"`
	RequiresHumanReview bool                   `json:"requires_human_review"`
	FilesModified       []string               `json:"files_modified,omitempty"`
	TestResults         *TestResults           `json:"test_results,omitempty"`
}

// InterventionType indicates what kind of human action is needed.
type InterventionType string

const (
	InterventionConfirm InterventionType = "confirm"
	InterventionEdit    InterventionType = "edit"
	InterventionApprove InterventionType = "approve"
	InterventionInput   InterventionType = "input"
)

// InterventionPoint describes where and why a stage needs human input.
type InterventionPoint struct {
	StageName string           `json:"stage_name"`
	Type      InterventionType `json:"type"`
	Message   string           `json:"message"`
	Options   []string         `json:"options,omitempty"`
	Data      interface{}      `json:"data,omitempty"`
}

// Stage is the interface that every pipeline stage must implement.
type Stage interface {
	// Name returns the unique machine-readable name of the stage.
	Name() string
	// Type returns the stage type classification.
	Type() StageType
	// Process executes the stage logic and produces output.
	Process(ctx context.Context, input *StageInput) (*StageOutput, error)
	// HumanIntervention returns an intervention point if this stage
	// requires human input before or after processing. Returns nil
	// when no intervention is needed.
	HumanIntervention() *InterventionPoint
}

// PipelineStatus represents the current status of a pipeline run.
type PipelineStatus string

const (
	StatusPending   PipelineStatus = "pending"
	StatusRunning   PipelineStatus = "running"
	StatusPaused    PipelineStatus = "paused"
	StatusCompleted PipelineStatus = "completed"
	StatusFailed    PipelineStatus = "failed"
	StatusAborted   PipelineStatus = "aborted"
)

// PipelineState holds the full state of a pipeline execution.
type PipelineState struct {
	ID           string                  `json:"id"`
	Status       PipelineStatus          `json:"status"`
	CurrentStage string                  `json:"current_stage"`
	Input        string                  `json:"input"`
	StageOutputs map[string]*StageOutput `json:"stage_outputs"`
	HumanInputs  map[string]string       `json:"human_inputs"`
	ActiveStages []string                `json:"active_stages"`
	ReplayEvents []ReplayEvent           `json:"replay_events,omitempty"`
	FixLoopCount int                     `json:"fix_loop_count"`
	CreatedAt    time.Time               `json:"created_at"`
	UpdatedAt    time.Time               `json:"updated_at"`
	Error        string                  `json:"error,omitempty"`
	WorkspaceID  string                  `json:"workspace_id,omitempty"`
}

// ReplayEvent records a human-triggered downstream replay.
type ReplayEvent struct {
	Stage         string    `json:"stage"`
	Input         string    `json:"input,omitempty"`
	ClearedStages []string  `json:"cleared_stages"`
	CreatedAt     time.Time `json:"created_at"`
}

// NewPipelineState creates a new PipelineState with sensible defaults.
func NewPipelineState(input, workspaceID string) *PipelineState {
	now := time.Now()
	return &PipelineState{
		ID:           uuid.New().String(),
		Status:       StatusPending,
		Input:        input,
		WorkspaceID:  workspaceID,
		StageOutputs: make(map[string]*StageOutput),
		HumanInputs:  make(map[string]string),
		ActiveStages: StageNames(),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// StageMetas returns a copy of the default stage metadata slice.
func StageMetas() []StageMeta {
	out := make([]StageMeta, len(defaultStageMetas))
	copy(out, defaultStageMetas)
	return out
}

// StageNames returns the ordered list of all stage names.
func StageNames() []string {
	names := make([]string, len(defaultStageMetas))
	for i, m := range defaultStageMetas {
		names[i] = m.Name
	}
	return names
}

// StageLabel returns the human-friendly label for a stage name,
// or the name itself if the stage is unknown.
func StageLabel(name string) string {
	for _, m := range defaultStageMetas {
		if m.Name == name {
			return m.Label
		}
	}
	return name
}

// ClearOutputsFromStage removes outputs for stage and every downstream stage.
func ClearOutputsFromStage(outputs map[string]*StageOutput, activeStages []string, stage string) []string {
	if outputs == nil {
		return nil
	}
	stageIdx := -1
	for i, name := range activeStages {
		if name == stage {
			stageIdx = i
			break
		}
	}
	if stageIdx < 0 {
		return nil
	}
	var cleared []string
	for i := stageIdx; i < len(activeStages); i++ {
		name := activeStages[i]
		if _, ok := outputs[name]; ok {
			cleared = append(cleared, name)
			delete(outputs, name)
		}
	}
	return cleared
}
