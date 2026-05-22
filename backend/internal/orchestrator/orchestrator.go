package orchestrator

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/model"
	"github.com/super-individual/backend/internal/pipeline"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// PipelineEvent represents an event emitted during pipeline execution.
type PipelineEvent struct {
	Type       string      `json:"type"`
	PipelineID string      `json:"pipeline_id"`
	Stage      string      `json:"stage,omitempty"`
	Data       interface{} `json:"data,omitempty"`
	Timestamp  time.Time   `json:"timestamp"`
}

// Orchestrator manages pipeline execution lifecycle.
type Orchestrator struct {
	store   *pipeline.PipelineStore
	llm     *llm.Client
	ws      *workspace.Workspace
	cfg     *config.Config
	stages  map[string]pipeline.Stage
	skills  *skill.Registry
	mu      sync.RWMutex
	running map[string]context.CancelFunc

	// OnEvent is called when a pipeline event occurs. Wire this to a WebSocket
	// hub or any other event consumer.
	OnEvent func(event PipelineEvent)
}

// New creates a new Orchestrator with all dependencies.
func New(store *pipeline.PipelineStore, llmClient *llm.Client, ws *workspace.Workspace, cfg *config.Config) *Orchestrator {
	o := &Orchestrator{
		store:   store,
		llm:     llmClient,
		ws:      ws,
		cfg:     cfg,
		stages:  make(map[string]pipeline.Stage),
		running: make(map[string]context.CancelFunc),
	}

	// Load skills from YAML files
	if reg, err := skill.Load(cfg.Skill.Dir); err == nil {
		o.skills = reg
	} else {
		fmt.Printf("Warning: failed to load skills: %v\n", err)
		o.skills = skill.NewRegistry()
	}

	o.registerStages()
	return o
}

// registerStages creates and registers all pipeline stages using the
// concrete stage implementations from the pipeline package.
func (o *Orchestrator) registerStages() {
	// Look up skill for clarify stage
	var clarifySkill *skill.Skill
	if o.skills != nil {
		if s, ok := o.skills.Get("clarify"); ok {
			clarifySkill = s
		}
	}

	o.stages["clarify"] = pipeline.NewClarifyStage(o.llm, o.ws, o.cfg, clarifySkill)
	o.stages["design"] = pipeline.NewDesignStage(o.llm, o.ws, o.cfg)
	o.stages["plan"] = pipeline.NewPlanStage(o.llm, o.ws, o.cfg)
	o.stages["locate"] = pipeline.NewLocateStage(o.llm, o.ws, o.cfg)
	o.stages["generate"] = pipeline.NewGenerateStage(o.llm, o.ws, o.cfg)
	o.stages["develop"] = pipeline.NewDevelopStage(o.llm, o.ws, o.cfg)
	o.stages["test"] = pipeline.NewTestStage(o.llm, o.ws, o.cfg)
	o.stages["review"] = pipeline.NewReviewStage(o.llm, o.ws, o.cfg)
	o.stages["deploy"] = pipeline.NewDeployStage(o.llm, o.ws, o.cfg)
	o.stages["knowledge"] = pipeline.NewKnowledgeStage(o.llm, o.ws, o.cfg)
}

// emit sends an event to the configured consumer.
func (o *Orchestrator) emit(event PipelineEvent) {
	if o.OnEvent != nil {
		o.OnEvent(event)
	}
}

// Start creates and runs a new pipeline.
func (o *Orchestrator) Start(ctx context.Context, input string) (*pipeline.PipelineState, error) {
	state := pipeline.NewPipelineState(input)
	state.Status = pipeline.StatusRunning
	if err := o.store.Save(state); err != nil {
		return nil, fmt.Errorf("failed to save initial state: %w", err)
	}

	o.emit(PipelineEvent{
		Type:       "pipeline_start",
		PipelineID: state.ID,
		Data:       state,
		Timestamp:  time.Now(),
	})

	pipelineCtx, cancel := context.WithCancel(ctx)
	o.mu.Lock()
	o.running[state.ID] = cancel
	o.mu.Unlock()

	go o.run(pipelineCtx, state)

	return state, nil
}

// Resume resumes a paused pipeline.
func (o *Orchestrator) Resume(ctx context.Context, pipelineID string) error {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return fmt.Errorf("pipeline not found: %w", err)
	}
	if state.Status != pipeline.StatusPaused {
		return fmt.Errorf("pipeline is not paused (status: %s)", state.Status)
	}

	state.Status = pipeline.StatusRunning
	state.UpdatedAt = time.Now()
	if err := o.store.Save(state); err != nil {
		return fmt.Errorf("failed to save state: %w", err)
	}

	pipelineCtx, cancel := context.WithCancel(ctx)
	o.mu.Lock()
	o.running[state.ID] = cancel
	o.mu.Unlock()

	go o.run(pipelineCtx, state)

	return nil
}

// InjectInput adds human input for a stage.
func (o *Orchestrator) InjectInput(ctx context.Context, pipelineID, stage, input string) error {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return fmt.Errorf("pipeline not found: %w", err)
	}

	state.HumanInputs[stage] = input
	state.UpdatedAt = time.Now()
	return o.store.Save(state)
}

// GetStatus returns the current pipeline state.
func (o *Orchestrator) GetStatus(pipelineID string) (*pipeline.PipelineState, error) {
	return o.store.Load(pipelineID)
}

// List returns all pipeline states.
func (o *Orchestrator) List() ([]*pipeline.PipelineState, error) {
	return o.store.List()
}

// ListAsModel converts all pipeline states to the model.Pipeline format
// for backward compatibility with existing API consumers.
func (o *Orchestrator) ListAsModel() ([]*model.Pipeline, error) {
	states, err := o.store.List()
	if err != nil {
		return nil, err
	}
	var result []*model.Pipeline
	for _, s := range states {
		result = append(result, stateToModel(s))
	}
	return result, nil
}

// GetStatusAsModel returns a pipeline state in model.Pipeline format.
func (o *Orchestrator) GetStatusAsModel(pipelineID string) (*model.Pipeline, error) {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return nil, err
	}
	return stateToModel(state), nil
}

// stateToModel converts a pipeline.PipelineState to a model.Pipeline.
func stateToModel(s *pipeline.PipelineState) *model.Pipeline {
	if s == nil {
		return nil
	}
	p := &model.Pipeline{
		ID:           s.ID,
		CurrentStage: s.CurrentStage,
		Input:        s.Input,
		HumanInputs:  s.HumanInputs,
		Error:        s.Error,
		CreatedAt:    s.CreatedAt,
		UpdatedAt:    s.UpdatedAt,
		StageOutputs: make(map[string]*model.StageOutput),
	}

	switch s.Status {
	case pipeline.StatusPending:
		p.Status = model.StatusCreated
	case pipeline.StatusRunning:
		p.Status = model.StatusRunning
	case pipeline.StatusPaused:
		p.Status = model.StatusPaused
	case pipeline.StatusCompleted:
		p.Status = model.StatusCompleted
	case pipeline.StatusFailed:
		p.Status = model.StatusFailed
	case pipeline.StatusAborted:
		p.Status = model.StatusAborted
	}

	for name, out := range s.StageOutputs {
		if out == nil {
			continue
		}
		p.StageOutputs[name] = &model.StageOutput{
			Stage:      name,
			Result:     out.Result,
			Data:       out.Data,
			Confidence: float64(out.Confidence),
			CreatedAt:  time.Now(),
		}
		if out.TestResults != nil {
			p.StageOutputs[name].Data["test_total"] = out.TestResults.Total
			p.StageOutputs[name].Data["test_passed"] = out.TestResults.Passed
			p.StageOutputs[name].Data["test_failed"] = out.TestResults.Failed
		}
	}

	return p
}

// Abort cancels a running pipeline.
func (o *Orchestrator) Abort(pipelineID string) error {
	o.mu.Lock()
	cancel, ok := o.running[pipelineID]
	if ok {
		cancel()
		delete(o.running, pipelineID)
	}
	o.mu.Unlock()

	if !ok {
		return fmt.Errorf("pipeline not running: %s", pipelineID)
	}

	state, err := o.store.Load(pipelineID)
	if err != nil {
		return err
	}
	state.Status = pipeline.StatusAborted
	state.UpdatedAt = time.Now()
	return o.store.Save(state)
}

// Delete removes a pipeline from the store.
func (o *Orchestrator) Delete(pipelineID string) error {
	// Try to abort first (ignore error if not running).
	_ = o.Abort(pipelineID)
	return o.store.Delete(pipelineID)
}

// run executes the pipeline stages in order.
func (o *Orchestrator) run(ctx context.Context, state *pipeline.PipelineState) {
	defer func() {
		o.mu.Lock()
		delete(o.running, state.ID)
		o.mu.Unlock()
	}()

	// Determine active stages. Start with all configured stages.
	activeStages := state.ActiveStages
	if len(activeStages) == 0 {
		activeStages = pipeline.StageNames()
	}

	// Initialize fix loop state if enabled.
	fixLoop := pipeline.NewFixLoopState(o.cfg.Pipeline.MaxIterations)

	// Find the stage to resume from (skip already completed stages).
	startIdx := 0
	for i, stageName := range activeStages {
		if _, exists := state.StageOutputs[stageName]; !exists {
			startIdx = i
			break
		}
		startIdx = i + 1
	}

	for i := startIdx; i < len(activeStages); i++ {
		select {
		case <-ctx.Done():
			state.Status = pipeline.StatusAborted
			state.UpdatedAt = time.Now()
			o.store.Save(state)
			return
		default:
		}

		stageName := activeStages[i]
		stage, ok := o.stages[stageName]
		if !ok {
			o.failPipeline(state, fmt.Sprintf("unknown stage: %s", stageName))
			return
		}

		// Build stage input from previous outputs + human inputs.
		stageInput := &pipeline.StageInput{
			UserInput:   state.Input,
			StageData:   buildStageData(state.StageOutputs),
			WorkingDir:  o.workingDir(),
			HumanInputs: state.HumanInputs,
		}

		// Emit stage_start event.
		state.CurrentStage = stageName
		state.Status = pipeline.StatusRunning
		state.UpdatedAt = time.Now()
		o.store.Save(state)

		o.emit(PipelineEvent{
			Type:       "stage_start",
			PipelineID: state.ID,
			Stage:      stageName,
			Data:       map[string]string{"label": pipeline.StageLabel(stageName)},
			Timestamp:  time.Now(),
		})

		// Execute stage.
		output, err := stage.Process(ctx, stageInput)
		if err != nil {
			o.failPipeline(state, fmt.Sprintf("stage %s failed: %v", stageName, err))
			return
		}

		// Save output.
		state.StageOutputs[stageName] = output
		state.UpdatedAt = time.Now()
		o.store.Save(state)

		// After clarify, reassess complexity if adaptive pipeline is enabled.
		if stageName == "clarify" && len(activeStages) > 3 {
			complexity := pipeline.AssessComplexity(output)
			newStages := pipeline.GetActiveStages(complexity)
			if len(newStages) != len(activeStages) {
				activeStages = newStages
				state.ActiveStages = newStages

				found := false
				for j, s := range activeStages {
					if _, exists := state.StageOutputs[s]; exists {
						continue
					}
					i = j - 1
					found = true
					break
				}
				if !found {
					break
				}
				o.store.Save(state)
			}
		}

		// Check if stage requires human intervention and no input exists yet.
		intervention := stage.HumanIntervention()
		if intervention != nil && o.cfg.Pipeline.EnableIntervention {
			if _, hasInput := state.HumanInputs[stageName]; !hasInput {
				state.Status = pipeline.StatusPaused
				state.UpdatedAt = time.Now()
				o.store.Save(state)

				o.emit(PipelineEvent{
					Type:       "stage_paused",
					PipelineID: state.ID,
					Stage:      stageName,
					Data:       intervention,
					Timestamp:  time.Now(),
				})
				return
			}
		}

		// Emit stage_complete event.
		o.emit(PipelineEvent{
			Type:       "stage_complete",
			PipelineID: state.ID,
			Stage:      stageName,
			Data:       output,
			Timestamp:  time.Now(),
		})

		// Test stage fix loop logic.
		if stageName == "test" && o.cfg.Pipeline.EnableFixLoop && output.TestResults != nil {
			if output.TestResults.Failed > 0 && fixLoop.ShouldRetry() {
				fixLoop.RecordAttempt(output.TestResults.Output, "retrying from generate stage")
				state.FixLoopCount = fixLoop.CurrentIteration
				o.store.Save(state)

				for j, s := range activeStages {
					if s == "generate" {
						i = j - 1
						break
					}
				}
				continue
			}
		}
	}

	// Pipeline completed successfully.
	state.Status = pipeline.StatusCompleted
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	o.emit(PipelineEvent{
		Type:       "pipeline_complete",
		PipelineID: state.ID,
		Data:       state,
		Timestamp:  time.Now(),
	})
}

// failPipeline marks a pipeline as failed and emits an event.
func (o *Orchestrator) failPipeline(state *pipeline.PipelineState, errMsg string) {
	state.Status = pipeline.StatusFailed
	state.Error = errMsg
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	o.emit(PipelineEvent{
		Type:       "pipeline_failed",
		PipelineID: state.ID,
		Stage:      state.CurrentStage,
		Data:       map[string]string{"error": errMsg},
		Timestamp:  time.Now(),
	})
}

// buildStageData converts stage outputs to a flat map for stage input.
func buildStageData(outputs map[string]*pipeline.StageOutput) map[string]interface{} {
	data := make(map[string]interface{}, len(outputs))
	for name, output := range outputs {
		if output == nil {
			continue
		}
		entry := map[string]interface{}{
			"result":     output.Result,
			"confidence": output.Confidence,
		}
		if output.Data != nil {
			for k, v := range output.Data {
				entry[k] = v
			}
		}
		if len(output.FilesModified) > 0 {
			entry["files_modified"] = output.FilesModified
		}
		if output.TestResults != nil {
			entry["test_results"] = output.TestResults
		}
		data[name] = entry
	}
	return data
}

// workingDir returns the workspace root or empty string.
func (o *Orchestrator) workingDir() string {
	if o.ws != nil {
		return o.ws.RootPath()
	}
	return ""
}

// Chat performs a simple LLM chat without pipeline involvement.
func (o *Orchestrator) Chat(ctx context.Context, message string) (string, error) {
	systemPrompt := "You are a helpful AI assistant for software development. You help users understand requirements, plan implementations, and answer technical questions."
	reply, _, err := o.llm.Chat(message, systemPrompt)
	if err != nil {
		return "", err
	}
	return reply, nil
}

// NewOrchestratorFromConfig is a convenience constructor that creates all
// dependencies from config and returns a ready-to-use Orchestrator.
func NewOrchestratorFromConfig(cfg *config.Config) (*Orchestrator, *pipeline.PipelineStore, error) {
	// Create LLM client.
	llmClient := llm.NewClient(
		cfg.Model.APIKey,
		cfg.Model.Model,
		cfg.Model.BaseURL,
		cfg.Model.MaxTokens,
		cfg.Model.Temperature,
	)

	// Create workspace if root exists.
	var ws *workspace.Workspace
	if info, err := os.Stat(cfg.Workspace.Root); err == nil && info.IsDir() {
		ws, _ = workspace.New(cfg.Workspace.Root)
	}

	// Create pipeline store.
	store, err := pipeline.NewPipelineStore(cfg.Storage.PipelineDir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create pipeline store: %w", err)
	}

	// Create orchestrator.
	orch := New(store, llmClient, ws, cfg)

	return orch, store, nil
}
