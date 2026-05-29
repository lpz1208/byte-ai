package orchestrator

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/model"
	"github.com/super-individual/backend/internal/pipeline"
	"github.com/super-individual/backend/internal/sandbox"
	"github.com/super-individual/backend/internal/wsmanager"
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
	store        *pipeline.PipelineStore
	llm          *llm.Client
	defaultModel *eino.GLMChatModel
	ws           *workspace.Workspace
	cfg          *config.Config
	stages       map[string]pipeline.Stage
	skills       *skill.Registry
	sandboxMgr   *sandbox.Manager
	wsMgr        *wsmanager.Manager
	mu           sync.RWMutex
	running      map[string]context.CancelFunc

	// Event subscription system for SSE streaming
	subMu sync.RWMutex
	subs  map[string]map[chan PipelineEvent]struct{}

	// OnEvent is called when a pipeline event occurs. Wire this to a WebSocket
	// hub or any other event consumer.
	OnEvent func(event PipelineEvent)
}

// New creates a new Orchestrator with all dependencies.
func New(store *pipeline.PipelineStore, llmClient *llm.Client, ws *workspace.Workspace, cfg *config.Config, sandboxMgr *sandbox.Manager, wsMgr *wsmanager.Manager) *Orchestrator {
	_, maxTokens, temp := cfg.ModelConfigForStage("")
	o := &Orchestrator{
		store:        store,
		llm:          llmClient,
		defaultModel: eino.NewGLMChatModel(llmClient, maxTokens, temp),
		ws:           ws,
		cfg:          cfg,
		sandboxMgr:   sandboxMgr,
		wsMgr:        wsMgr,
		stages:       make(map[string]pipeline.Stage),
		running:      make(map[string]context.CancelFunc),
		subs:         make(map[string]map[chan PipelineEvent]struct{}),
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
	// Helper to look up a skill by stage name.
	lookupSkill := func(name string) *skill.Skill {
		if o.skills != nil {
			if s, ok := o.skills.Get(name); ok {
				return s
			}
		}
		return nil
	}

	o.stages["coordinate"] = pipeline.NewCoordinateStage(o.llm, o.ws, o.cfg)
	o.stages["clarify"] = pipeline.NewClarifyStage(o.llm, o.ws, o.cfg, lookupSkill("clarify"))
	o.stages["design"] = pipeline.NewDesignStage(o.llm, o.ws, o.cfg, lookupSkill("design"))
	o.stages["plan"] = pipeline.NewPlanStage(o.llm, o.ws, o.cfg, lookupSkill("plan"))
	o.stages["locate"] = pipeline.NewLocateStage(o.llm, o.ws, o.cfg, lookupSkill("locate"))
	o.stages["generate"] = pipeline.NewGenerateStage(o.llm, o.ws, o.cfg, lookupSkill("generate"))
	o.stages["develop"] = pipeline.NewDevelopStage(o.llm, o.ws, o.cfg)
	o.stages["test"] = pipeline.NewTestStage(o.llm, o.ws, o.cfg, lookupSkill("test"))
	o.stages["review"] = pipeline.NewReviewStage(o.llm, o.ws, o.cfg, lookupSkill("review"))
	o.stages["deploy"] = pipeline.NewDeployStage(o.llm, o.ws, o.cfg)
	o.stages["knowledge"] = pipeline.NewKnowledgeStage(o.llm, o.ws, o.cfg)
}

// emit sends an event to the configured consumer and all subscribers.
func (o *Orchestrator) emit(event PipelineEvent) {
	if o.OnEvent != nil {
		log.Printf("[Orchestrator] Emitting event: type=%s, pipeline=%s, stage=%s",
			event.Type, event.PipelineID, event.Stage)
		o.OnEvent(event)
	} else {
		log.Printf("[Orchestrator] WARNING: No event handler configured")
	}

	// Forward to SSE subscribers
	o.subMu.RLock()
	if subs, ok := o.subs[event.PipelineID]; ok {
		for ch := range subs {
			select {
			case ch <- event:
			default:
				// Drop if subscriber is slow
			}
		}
	}
	o.subMu.RUnlock()
}

// Subscribe returns a channel that receives events for a specific pipeline.
func (o *Orchestrator) Subscribe(pipelineID string) chan PipelineEvent {
	ch := make(chan PipelineEvent, 64)
	o.subMu.Lock()
	if o.subs[pipelineID] == nil {
		o.subs[pipelineID] = map[chan PipelineEvent]struct{}{}
	}
	o.subs[pipelineID][ch] = struct{}{}
	o.subMu.Unlock()
	return ch
}

// Unsubscribe removes and closes a subscriber channel.
func (o *Orchestrator) Unsubscribe(pipelineID string, ch chan PipelineEvent) {
	o.subMu.Lock()
	if subs, ok := o.subs[pipelineID]; ok {
		delete(subs, ch)
		if len(subs) == 0 {
			delete(o.subs, pipelineID)
		}
	}
	o.subMu.Unlock()
	close(ch)
}

// Start creates and runs a new pipeline.
func (o *Orchestrator) Start(ctx context.Context, input string, workspaceID string) (*pipeline.PipelineState, error) {
	state := pipeline.NewPipelineState(input, workspaceID)
	state.Status = pipeline.StatusRunning
	if err := o.store.Save(state); err != nil {
		return nil, fmt.Errorf("failed to save initial state: %w", err)
	}

	// Create sandbox for this pipeline
	if o.sandboxMgr != nil {
		if workspaceID != "" && o.wsMgr != nil {
			if ws := o.wsMgr.Get(workspaceID); ws != nil {
				if _, err := o.sandboxMgr.CreateFrom(state.ID, ws.Path); err != nil {
					return nil, fmt.Errorf("failed to create sandbox from workspace: %w", err)
				}
			} else {
				if _, err := o.sandboxMgr.Create(state.ID); err != nil {
					return nil, fmt.Errorf("failed to create sandbox: %w", err)
				}
			}
		} else {
			if _, err := o.sandboxMgr.Create(state.ID); err != nil {
				return nil, fmt.Errorf("failed to create sandbox: %w", err)
			}
		}
	}

	o.emit(PipelineEvent{
		Type:       "pipeline_start",
		PipelineID: state.ID,
		Data:       state,
		Timestamp:  time.Now(),
	})

	// Use background context for pipeline, not HTTP request context
	pipelineCtx, cancel := context.WithCancel(context.Background())
	o.mu.Lock()
	o.running[state.ID] = cancel
	o.mu.Unlock()

	go o.run(pipelineCtx, state)

	return state, nil
}

// Resume resumes a paused or failed pipeline.
// A failed pipeline can be resumed if human input has been injected — this
// handles the case where the pipeline failed (e.g., LLM timeout) before the
// user could respond to an intervention prompt.
func (o *Orchestrator) Resume(ctx context.Context, pipelineID string) error {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return fmt.Errorf("pipeline not found: %w", err)
	}
	if state.Status != pipeline.StatusPaused && state.Status != pipeline.StatusFailed {
		return fmt.Errorf("pipeline is not paused or failed (status: %s)", state.Status)
	}

	// Clear the error when resuming from failed state
	if state.Status == pipeline.StatusFailed {
		log.Printf("[Orchestrator] 从失败状态恢复流水线: id=%s", pipelineID)
		state.Error = ""
	}

	// If user injected answers to an intervention stage that already has output,
	// remove that stage's output so it gets re-executed with the human answers.
	for stageName := range state.HumanInputs {
		if _, exists := state.StageOutputs[stageName]; exists {
			log.Printf("[Orchestrator] 重新执行阶段 %s（已收到人工输入）", stageName)
			delete(state.StageOutputs, stageName)
		}
	}

	state.Status = pipeline.StatusRunning
	state.UpdatedAt = time.Now()
	if err := o.store.Save(state); err != nil {
		return fmt.Errorf("failed to save state: %w", err)
	}

	// Use background context for pipeline, not HTTP request context
	pipelineCtx, cancel := context.WithCancel(context.Background())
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

// ListByWorkspace returns pipeline states filtered by workspace.
func (o *Orchestrator) ListByWorkspace(workspaceID string) ([]*pipeline.PipelineState, error) {
	all, err := o.store.List()
	if err != nil {
		return nil, err
	}
	var result []*pipeline.PipelineState
	for _, s := range all {
		if s.WorkspaceID == workspaceID {
			result = append(result, s)
		}
	}
	if result == nil {
		result = make([]*pipeline.PipelineState, 0)
	}
	return result, nil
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
		WorkspaceID:  s.WorkspaceID,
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
			CreatedAt:  s.UpdatedAt,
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

// Delete removes a pipeline from the store and cleans up its sandbox.
func (o *Orchestrator) Delete(pipelineID string) error {
	// Try to abort first (ignore error if not running).
	_ = o.Abort(pipelineID)
	// Clean up sandbox
	if o.sandboxMgr != nil {
		_ = o.sandboxMgr.Remove(pipelineID)
	}
	return o.store.Delete(pipelineID)
}

// GetWorkspacePath returns the filesystem path of a pipeline's sandbox.
func (o *Orchestrator) GetWorkspacePath(pipelineID string) (string, error) {
	if o.sandboxMgr == nil {
		return "", fmt.Errorf("sandbox not available")
	}
	ws, err := o.sandboxMgr.Get(pipelineID)
	if err != nil {
		return "", fmt.Errorf("sandbox not found: %w", err)
	}
	return ws.Root(), nil
}

// ListWorkspaceFiles returns the file tree for a pipeline's sandbox.
func (o *Orchestrator) ListWorkspaceFiles(pipelineID string) ([]workspace.FileInfo, error) {
	if o.sandboxMgr == nil {
		return nil, fmt.Errorf("sandbox not available")
	}
	ws, err := o.sandboxMgr.Get(pipelineID)
	if err != nil {
		return nil, fmt.Errorf("sandbox not found: %w", err)
	}
	return ws.ListFiles()
}

// ReadWorkspaceFile returns the content of a file in a pipeline's sandbox.
func (o *Orchestrator) ReadWorkspaceFile(pipelineID, relPath string) (*workspace.ReadResult, error) {
	if o.sandboxMgr == nil {
		return nil, fmt.Errorf("sandbox not available")
	}
	ws, err := o.sandboxMgr.Get(pipelineID)
	if err != nil {
		return nil, fmt.Errorf("sandbox not found: %w", err)
	}
	return ws.ReadFile(relPath)
}

// run executes the pipeline stages in order.
func (o *Orchestrator) run(ctx context.Context, state *pipeline.PipelineState) {
	log.Printf("[Orchestrator] ====== 流水线开始执行 ======")
	log.Printf("[Orchestrator] Pipeline ID: %s", state.ID)
	log.Printf("[Orchestrator] 用户输入: %s", truncateStr(state.Input, 200))

	defer func() {
		o.mu.Lock()
		delete(o.running, state.ID)
		o.mu.Unlock()
		log.Printf("[Orchestrator] 流水线 goroutine 退出: id=%s, status=%s", state.ID, state.Status)
	}()

	// Determine active stages. Start with all configured stages.
	activeStages := state.ActiveStages
	if len(activeStages) == 0 {
		activeStages = pipeline.StageNames()
	}
	log.Printf("[Orchestrator] 活跃阶段: %v", activeStages)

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
	log.Printf("[Orchestrator] 从第 %d 个阶段开始执行 (共 %d 个阶段)", startIdx, len(activeStages))

	for i := startIdx; i < len(activeStages); i++ {
		select {
		case <-ctx.Done():
			log.Printf("[Orchestrator] 上下文取消，中止流水线")
			state.Status = pipeline.StatusAborted
			state.UpdatedAt = time.Now()
			o.store.Save(state)
			return
		default:
		}

		stageName := activeStages[i]
		stageStartTime := time.Now()

		log.Printf("[Orchestrator] ====== 阶段 [%d/%d]: %s 开始 ======", i+1, len(activeStages), stageName)

		stage, ok := o.stages[stageName]
		if !ok {
			log.Printf("[Orchestrator] 未知阶段: %s", stageName)
			o.failPipeline(state, fmt.Sprintf("unknown stage: %s", stageName))
			return
		}

		// Resolve pipeline-specific workspace from sandbox.
		var pipelineWS *workspace.Workspace
		if o.sandboxMgr != nil {
			if ws, err := o.sandboxMgr.Get(state.ID); err == nil {
				pipelineWS = ws
				log.Printf("[Orchestrator] 使用沙箱工作空间: %s", ws.RootPath())
			}
		}
		if pipelineWS == nil {
			pipelineWS = o.ws
			log.Printf("[Orchestrator] 使用全局工作空间")
		}

			// Build workspace context for coordination
			workspaceContext := ""
			if state.WorkspaceID != "" && stageName == "coordinate" {
				workspaceContext = o.buildWorkspaceContext(state.WorkspaceID, state.ID)
				log.Printf("[Orchestrator] 工作空间协调上下文: %d 字符", len(workspaceContext))
			}

			// StreamCallback emits stage_stream events for SSE streaming
			streamCb := func(chunk string) {
				o.emit(PipelineEvent{
					Type:       "stage_stream",
					PipelineID: state.ID,
					Stage:      stageName,
					Data:       map[string]string{"chunk": chunk},
					Timestamp:  time.Now(),
				})
			}

			stageInput := &pipeline.StageInput{
				UserInput:         state.Input,
				StageData:         buildStageData(state.StageOutputs),
				WorkingDir:        o.workingDirForPipeline(state.ID),
				HumanInputs:       state.HumanInputs,
				Workspace:         pipelineWS,
				WorkspaceContext:  workspaceContext,
				StreamCallback:    streamCb,
			}

			log.Printf("[Orchestrator] 阶段输入准备完成: working_dir=%s, prev_stages=%d",
				stageInput.WorkingDir, len(state.StageOutputs))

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
		log.Printf("[Orchestrator] 阶段 %s: 调用 Process()", stageName)
		output, err := stage.Process(ctx, stageInput)
		stageElapsed := time.Since(stageStartTime)

		if err != nil {
			log.Printf("[Orchestrator] 阶段 %s 失败 (耗时 %s): %v", stageName, stageElapsed, err)
			o.failPipeline(state, fmt.Sprintf("stage %s failed: %v", stageName, err))
			return
		}

		log.Printf("[Orchestrator] 阶段 %s 成功 (耗时 %s): result=%s, confidence=%.2f",
			stageName, stageElapsed, truncateStr(output.Result, 100), output.Confidence)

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
				// 先发出 stage_complete，确保前端收到阶段输出数据
				o.emit(PipelineEvent{
					Type:       "stage_complete",
					PipelineID: state.ID,
					Stage:      stageName,
					Data:       output,
					Timestamp:  time.Now(),
				})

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

				// Update fix_loop_state in test output so generate stage can see current iteration
				if output.Data != nil {
					output.Data["fix_loop_state"] = map[string]interface{}{
						"max_iterations":    fixLoop.MaxIterations,
						"current_iteration": fixLoop.CurrentIteration,
						"last_error":        fixLoop.LastError,
						"last_fix":          fixLoop.LastFix,
					}
				}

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
	log.Printf("[Orchestrator] ====== 流水线全部阶段执行完毕 ======")
	state.Status = pipeline.StatusCompleted
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	log.Printf("[Orchestrator] 流水线完成: id=%s, 阶段数=%d", state.ID, len(state.StageOutputs))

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

// buildStageData flattens all stage outputs into a single map.
// Each stage's Data fields are merged at the top level so downstream
// stages can read "user_story", "success_files", etc. directly.
func buildStageData(outputs map[string]*pipeline.StageOutput) map[string]interface{} {
	data := make(map[string]interface{})
	for name, output := range outputs {
		if output == nil {
			continue
		}
		// Merge stage Data fields into top level
		if output.Data != nil {
			for k, v := range output.Data {
				data[k] = v
			}
		}
		// Preserve stage-level metadata under prefixed keys
		data["_"+name+"_result"] = output.Result
		if len(output.FilesModified) > 0 {
			data["files_modified"] = output.FilesModified
		}
		if output.TestResults != nil {
			data["test_results"] = output.TestResults
			data["test_total"] = output.TestResults.Total
			data["test_passed"] = output.TestResults.Passed
			data["test_failed"] = output.TestResults.Failed
		}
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

// workingDirForPipeline returns the sandbox directory for a pipeline, or
// falls back to the global workspace root.
func (o *Orchestrator) workingDirForPipeline(pipelineID string) string {
	if o.sandboxMgr != nil {
		if ws, err := o.sandboxMgr.Get(pipelineID); err == nil {
			return ws.RootPath()
		}
	}
	return o.workingDir()
}

// Chat performs a simple LLM chat without pipeline involvement.
func (o *Orchestrator) Chat(ctx context.Context, message string) (string, error) {
	systemPrompt := "You are a helpful AI assistant for software development. You help users understand requirements, plan implementations, and answer technical questions."
	reply, err := o.defaultModel.Chat(ctx, systemPrompt, message)
	if err != nil {
		return "", err
	}
	return reply, nil
}

// NewOrchestratorFromConfig is a convenience constructor that creates all
// dependencies from config and returns a ready-to-use Orchestrator.
func NewOrchestratorFromConfig(cfg *config.Config) (*Orchestrator, *pipeline.PipelineStore, *wsmanager.Manager, error) {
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
		return nil, nil, nil, fmt.Errorf("failed to create pipeline store: %w", err)
	}

	// Create sandbox manager.
	var sandboxMgr *sandbox.Manager
	if cfg.Workspace.Root != "" && cfg.Storage.SandboxDir != "" {
		if sm, err := sandbox.New(cfg.Workspace.Root, cfg.Storage.SandboxDir); err == nil {
			sandboxMgr = sm
		}
	}

	// Create orchestrator.
	wsMgr := wsmanager.NewManager(cfg.Storage.PipelineDir)
	orch := New(store, llmClient, ws, cfg, sandboxMgr, wsMgr)

	return orch, store, wsMgr, nil
}

// buildWorkspaceContext collects data from other pipelines in the same workspace
// to provide context for coordination checks.
func (o *Orchestrator) buildWorkspaceContext(workspaceID, excludePipelineID string) string {
	allPipelines, err := o.store.List()
	if err != nil {
		return ""
	}

	var context strings.Builder
	context.WriteString("当前工作空间有以下正在进行的任务：\n")

	count := 0
	for _, p := range allPipelines {
		// Skip pipelines from other workspaces or the excluded pipeline
		if p.WorkspaceID != workspaceID || p.ID == excludePipelineID {
			continue
		}

		// Only include running or paused pipelines
		if p.Status != pipeline.StatusRunning && p.Status != pipeline.StatusPaused {
			continue
		}

		count++

		// Get task summary from clarify stage
		taskSummary := "未知任务"
		if clarifyOut, exists := p.StageOutputs["clarify"]; exists && clarifyOut != nil {
			if us, ok := clarifyOut.Data["user_story"]; ok {
				taskSummary = fmt.Sprintf("%v", us)
			}
		}

		// Get affected files from locate stage
		var files []string
		if locateOut, exists := p.StageOutputs["locate"]; exists && locateOut != nil {
			if fm, ok := locateOut.Data["files_modified"]; ok {
				switch v := fm.(type) {
				case []string:
					files = v
				case []interface{}:
					for _, f := range v {
						if s, ok := f.(string); ok {
							files = append(files, s)
						}
					}
				}
			}
		}

		context.WriteString(fmt.Sprintf("- 任务%d: %s\n", count, taskSummary))
		if len(files) > 0 {
			context.WriteString(fmt.Sprintf("  涉及文件: %v\n", files))
		}
		context.WriteString(fmt.Sprintf("  Pipeline ID: %s\n", p.ID))
		context.WriteString(fmt.Sprintf("  当前阶段: %s\n", p.CurrentStage))
	}

	if count == 0 {
		return ""
	}

	return context.String()
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
