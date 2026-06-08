package pipeline

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/skill"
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
// activeStages determines the ordered list of stages for this pipeline;
// if empty, defaults to all registered stages in canonical order
// (stageOrderMap). When a skill registry is available at the call site,
// prefer passing the result of StageNamesFromRegistry(reg) explicitly so
// the YAML `order` metadata is honored.
func NewPipelineState(input, workspaceID string, activeStages ...[]string) *PipelineState {
	now := time.Now()
	stages := StageNames()
	if len(activeStages) > 0 && len(activeStages[0]) > 0 {
		stages = activeStages[0]
	}
	return &PipelineState{
		ID:           uuid.New().String(),
		Status:       StatusPending,
		Input:        input,
		WorkspaceID:  workspaceID,
		StageOutputs: make(map[string]*StageOutput),
		HumanInputs:  make(map[string]string),
		ActiveStages: stages,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// StageMetas returns metadata for all registered stages.
// When a skill registry is provided, labels are sourced from YAML.
func StageMetas(skills ...*skill.Registry) []StageMeta {
	var reg *skill.Registry
	if len(skills) > 0 {
		reg = skills[0]
	}
	names := StageNamesFromRegistry(reg)
	out := make([]StageMeta, 0, len(names))
	for _, name := range names {
		label := StageLabelFromRegistry(reg, name)
		out = append(out, StageMeta{
			Name:  name,
			Label: label,
			Type:  StageType(name),
		})
	}
	return out
}

// StageNames returns the ordered list of all stage names from registered
// factories in canonical order (stageOrderMap). Stages not in the map are
// appended at the end in alphabetical order. Callers needing skill-YAML
// ordering should use StageNamesFromRegistry(reg) instead.
func StageNames() []string {
	return ReorderStagesByCanonical(RegisteredStageNames())
}

// StageNamesFromRegistry returns stage names ordered by skill YAML metadata.
func StageNamesFromRegistry(reg *skill.Registry) []string {
	return RegisteredStageNamesSorted(reg)
}

// StageLabel returns the human-friendly label for a stage name.
// When a skill registry is available, it uses the YAML label.
func StageLabel(name string) string {
	return StageLabelFromRegistry(nil, name)
}

// StageLabelFromRegistry returns the stage label from skill YAML if available.
func StageLabelFromRegistry(reg *skill.Registry, name string) string {
	if reg != nil {
		if sk, ok := reg.Get(name); ok && sk.Label != "" {
			return sk.Label
		}
	}
	// Fallback: use the stage name as-is
	return name
}

// stageOrderMap provides a stable ordering for stages without YAML metadata.
var stageOrderMap = map[string]int{
	"coordinate": 10,
	"clarify":    20,
	"design":     30,
	"plan":       40,
	"locate":     50,
	"generate":   60,
	"develop":    70,
	"test":       80,
	"review":     90,
	"deploy":     100,
	"knowledge":  110,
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

// EnsureStageOrder sorts stage names by their canonical order.
func EnsureStageOrder(names []string) {
	sort.Slice(names, func(i, j int) bool {
		oi, oki := stageOrderMap[names[i]]
		oj, okj := stageOrderMap[names[j]]
		if oki && okj {
			return oi < oj
		}
		if oki {
			return true
		}
		if okj {
			return false
		}
		return names[i] < names[j]
	})
}

// ReorderStagesByCanonical returns a new slice containing the same stages as
// `names` but sorted by the canonical stageOrderMap. Stages not in the map
// are appended at the end in alphabetical order. The input slice is not
// modified.
//
// Use this when no skill registry is available; otherwise prefer
// ReorderStagesByRegistry which honors YAML `order` metadata.
func ReorderStagesByCanonical(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	out := make([]string, len(names))
	copy(out, names)
	EnsureStageOrder(out)
	return out
}

// ReorderStagesByRegistry reorders `names` to match the canonical order
// defined by the skill registry's YAML `order` field. Stages present in
// `names` but missing from the registry are appended at the end in input
// order. Stages in the registry but not in `names` are excluded. Returns a
// new slice; the input is not modified.
//
// When `reg` is nil or returns no ordered names, falls back to
// ReorderStagesByCanonical.
func ReorderStagesByRegistry(names []string, reg *skill.Registry) []string {
	if len(names) == 0 {
		return nil
	}
	ordered := RegisteredStageNamesSorted(reg)
	if len(ordered) == 0 {
		return ReorderStagesByCanonical(names)
	}
	inNames := make(map[string]bool, len(names))
	for _, n := range names {
		inNames[n] = true
	}
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, n := range ordered {
		if inNames[n] {
			out = append(out, n)
			seen[n] = true
		}
	}
	// Append any stages not represented in the registry, in their original
	// input order, so we never silently drop a registered stage.
	for _, n := range names {
		if !seen[n] {
			out = append(out, n)
			seen[n] = true
		}
	}
	return out
}

// EqualStringSlices reports whether two string slices have the same length
// and the same elements in the same order. Used to decide whether stage
// list mutations need to be persisted.
func EqualStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
