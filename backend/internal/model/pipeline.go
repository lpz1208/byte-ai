package model

import (
	"time"

	"github.com/google/uuid"
)

// PipelineStatus represents the status of a pipeline
type PipelineStatus string

const (
	StatusCreated   PipelineStatus = "created"
	StatusRunning   PipelineStatus = "running"
	StatusPaused    PipelineStatus = "paused"
	StatusCompleted PipelineStatus = "completed"
	StatusFailed    PipelineStatus = "failed"
	StatusAborted   PipelineStatus = "aborted"
)

// Pipeline represents an end-to-end delivery pipeline
type Pipeline struct {
	ID            string                 `json:"id"`
	Status        PipelineStatus        `json:"status"`
	CurrentStage  string                 `json:"current_stage"`
	Input         string                 `json:"input"`
	StageOutputs  map[string]*StageOutput `json:"stage_outputs"`
	HumanInputs   map[string]string      `json:"human_inputs"`
	WorkspaceID   string                 `json:"workspace_id,omitempty"`
	Error         string                 `json:"error,omitempty"`
	CreatedAt     time.Time              `json:"created_at"`
	UpdatedAt     time.Time              `json:"updated_at"`
	CompletedAt   *time.Time             `json:"completed_at,omitempty"`
}

// StageOutput represents the output of a pipeline stage
type StageOutput struct {
	Stage      string                 `json:"stage"`
	Result     string                 `json:"result"`
	Data       map[string]interface{} `json:"data,omitempty"`
	Confidence float64                `json:"confidence"`
	TokenUsage *TokenUsage            `json:"token_usage,omitempty"`
	Duration   time.Duration          `json:"duration"`
	Error      string                 `json:"error,omitempty"`
	CreatedAt  time.Time              `json:"created_at"`
}

// TokenUsage represents token usage statistics
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// NewPipeline creates a new pipeline
func NewPipeline(input string) *Pipeline {
	now := time.Now()
	return &Pipeline{
		ID:           uuid.New().String(),
		Status:       StatusCreated,
		Input:        input,
		StageOutputs: make(map[string]*StageOutput),
		HumanInputs:  make(map[string]string),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

// AddStageOutput adds output for a stage
func (p *Pipeline) AddStageOutput(output *StageOutput) {
	p.StageOutputs[output.Stage] = output
	p.CurrentStage = output.Stage
	p.UpdatedAt = time.Now()
}

// AddHumanInput adds human input for a stage
func (p *Pipeline) AddHumanInput(stage, input string) {
	p.HumanInputs[stage] = input
	p.UpdatedAt = time.Now()
}

// GetStageOutput retrieves output for a stage
func (p *Pipeline) GetStageOutput(stage string) (*StageOutput, bool) {
	output, exists := p.StageOutputs[stage]
	return output, exists
}

// HasHumanInput checks if human input exists for a stage
func (p *Pipeline) HasHumanInput(stage string) bool {
	_, exists := p.HumanInputs[stage]
	return exists
}

// MarkRunning marks pipeline as running
func (p *Pipeline) MarkRunning() {
	p.Status = StatusRunning
	p.UpdatedAt = time.Now()
}

// MarkPaused marks pipeline as paused
func (p *Pipeline) MarkPaused(stage string) {
	p.Status = StatusPaused
	p.CurrentStage = stage
	p.UpdatedAt = time.Now()
}

// MarkCompleted marks pipeline as completed
func (p *Pipeline) MarkCompleted() {
	now := time.Now()
	p.Status = StatusCompleted
	p.CompletedAt = &now
	p.UpdatedAt = now
}

// MarkFailed marks pipeline as failed
func (p *Pipeline) MarkFailed(err string) {
	p.Status = StatusFailed
	p.Error = err
	p.UpdatedAt = time.Now()
}

// IsFinal returns true if pipeline is in a final state
func (p *Pipeline) IsFinal() bool {
	return p.Status == StatusCompleted ||
		p.Status == StatusFailed ||
		p.Status == StatusAborted
}
