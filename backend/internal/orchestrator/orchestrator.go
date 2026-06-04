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
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/pipeline"
	"github.com/super-individual/backend/internal/sandbox"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
	"github.com/super-individual/backend/internal/wsmanager"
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
	permHandler  *permission.Handler
	mu           sync.RWMutex
	running      map[string]context.CancelFunc

	// Event subscription system for SSE streaming
	subMu sync.RWMutex
	subs  map[string]map[chan PipelineEvent]struct{}

	// OnEvent is called when a pipeline event occurs. Wire this to a WebSocket
	// hub or any other event consumer.
	OnEvent func(event PipelineEvent)

	// contextWindow caches the model's context window size (in tokens).
	// Initialised once at startup via FetchModelContextWindow.
	contextWindow int

	// compactionMu serialises compaction operations within a single pipeline.
	compactionMu sync.Mutex
}

// New creates a new Orchestrator with all dependencies.
func New(store *pipeline.PipelineStore, llmClient *llm.Client, ws *workspace.Workspace, cfg *config.Config, sandboxMgr *sandbox.Manager, wsMgr *wsmanager.Manager, permHandler *permission.Handler) *Orchestrator {
	_, maxTokens, temp := cfg.ModelConfigForStage("")
	o := &Orchestrator{
		store:        store,
		llm:          llmClient,
		defaultModel: eino.NewGLMChatModel(llmClient, maxTokens, temp),
		ws:           ws,
		cfg:          cfg,
		sandboxMgr:   sandboxMgr,
		wsMgr:        wsMgr,
		permHandler:  permHandler,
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

	// Detect model context window
	o.initContextWindow()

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
	// Skip verbose logging for high-frequency stream events to reduce log noise.
	// stage_stream events fire per LLM chunk (often 100+ per stage) and don't need
	// individual log lines — the meaningful progress is logged by the stages themselves.
	switch event.Type {
	case "stage_stream":
		// Forward silently — stage_start/stage_complete handle the lifecycle logging
	default:
		log.Printf("[Orchestrator] 事件: type=%s, pipeline=%s, stage=%s",
			event.Type, event.PipelineID, event.Stage)
	}

	if o.OnEvent != nil {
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

// ResolvePermission forwards a user permission response to the handler.
// This is called from the HTTP router when the frontend posts a decision.
func (o *Orchestrator) ResolvePermission(resp *permission.Response) error {
	if o.permHandler == nil {
		return fmt.Errorf("permission system not enabled")
	}
	return o.permHandler.ResolvePermission(resp)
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
	// If pipeline is already running, the resume is a no-op — likely a race
	// between the SSE event and the client's resume call.
	if state.Status == pipeline.StatusRunning {
		log.Printf("[Orchestrator] Resume called on running pipeline %s (no-op)", pipelineID)
		return nil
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
	log.Printf("[Orchestrator] 用户输入: %s", pipeline.TruncateString(state.Input, 200))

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

	// Keep legacy fix-loop state inert. Build/test failures are now stage
	// outputs for the LLM/user to inspect rather than automatic rewind triggers.
	fixLoop := pipeline.NewFixLoopState(o.cfg.Pipeline.MaxIterations)
	fixLoopExhausted := false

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
			UserInput:        state.Input,
			StageData:        buildStageData(state.StageOutputs),
			WorkingDir:       o.workingDirForPipeline(state.ID),
			HumanInputs:      state.HumanInputs,
			Workspace:        pipelineWS,
			WorkspaceContext: workspaceContext,
			StreamCallback:   streamCb,
			PermHandler:      o.permHandler,
			PipelineID:       state.ID,
			UseAgent:         o.cfg.Pipeline.UseAgent,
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
			stageName, stageElapsed, pipeline.TruncateString(output.Result, 100), output.Confidence)

		// Save output.
		state.StageOutputs[stageName] = output
		state.UpdatedAt = time.Now()
		o.store.Save(state)

		// --- Pre-compaction: prune old tool outputs ---
		if o.cfg.Context.Compaction.PruneToolOutputs {
			pipeline.PruneToolOutputs(
				state.StageOutputs,
				activeStages,
				o.cfg.Context.Compaction.PruneProtectTokens,
			)
		}

		// --- Context overflow detection & auto compaction ---
		if o.cfg.Context.Compaction.Enabled && o.cfg.Context.Compaction.Auto {
			totalTokens := pipeline.EstimateStageDataTokens(buildStageData(state.StageOutputs))
			if overflowTokens := pipeline.IsOverflow(totalTokens, o.contextWindow, o.cfg); overflowTokens > 0 {
				log.Printf("[Orchestrator] 上下文溢出 (%d tokens, 窗口 %d)，触发压缩", overflowTokens, o.contextWindow)
				preserveTokens := pipeline.PreserveRecentTokens(
					o.contextWindow,
					o.cfg.Context.Compaction.Buffer,
					o.cfg.Context.Compaction.PreserveRecentTokens,
				)
				if err := o.compactStagesAdaptive(ctx, state, activeStages, preserveTokens); err != nil {
					log.Printf("[Orchestrator] 压缩失败: %v，继续使用原始上下文", err)
				}
			}
		}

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

		// Emit stage_complete event.
		o.emit(PipelineEvent{
			Type:       "stage_complete",
			PipelineID: state.ID,
			Stage:      stageName,
			Data:       output,
			Timestamp:  time.Now(),
		})

		// Develop stage fix loop — react to build/test validation failures.
		// When the develop stage detects that generated code fails to build or
		// pass tests, rewind to the generate stage with error context so the
		// LLM can produce corrected code. This shares the same fixLoop counter
		// as the test-stage fix loop below, ensuring the total retry budget is
		// respected across both stages.
		if stageName == "develop" && o.cfg.Pipeline.EnableFixLoop && !o.cfg.Pipeline.UseAgent && output.Data != nil {
			buildFailed, _ := output.Data["build_failed"].(bool)
			testFailed, _ := output.Data["test_failed"].(bool)
			if (buildFailed || testFailed) && fixLoop.ShouldRetry() {
				// Combine build and test error context for the LLM
				var errorParts []string
				if br, ok := output.Data["build_result"].(string); ok && br != "" {
					errorParts = append(errorParts, br)
				}
				if tr, ok := output.Data["test_result"].(string); ok && tr != "" {
					errorParts = append(errorParts, tr)
				}
				combinedError := strings.Join(errorParts, "\n\n")

				fixLoop.RecordAttempt(combinedError, "retrying from generate stage due to develop validation failure")
				state.FixLoopCount = fixLoop.CurrentIteration

				// Inject fix_loop_state into develop output so generate stage sees it
				output.Data["fix_loop_state"] = map[string]interface{}{
					"max_iterations":    fixLoop.MaxIterations,
					"current_iteration": fixLoop.CurrentIteration,
					"last_error":        fixLoop.LastError,
					"last_fix":          fixLoop.LastFix,
				}

				log.Printf("[Orchestrator] Develop 阶段校验失败（构建=%v, 测试=%v），回退到 generate（第 %d/%d 次重试）",
					buildFailed, testFailed, fixLoop.CurrentIteration, fixLoop.MaxIterations)

				o.store.Save(state)

				for j, s := range activeStages {
					if s == "generate" {
						i = j - 1
						break
					}
				}
				continue
			}
			// Retries exhausted but validation still failing
			if (buildFailed || testFailed) && !fixLoop.ShouldRetry() {
				fixLoopExhausted = true
				log.Printf("[Orchestrator] Develop 阶段校验仍然失败，但重试次数已用完 (fix loop exhausted)")
			}
		}

		// Test stage fix loop logic.
		if stageName == "test" && o.cfg.Pipeline.EnableFixLoop && !o.cfg.Pipeline.UseAgent && output.TestResults != nil {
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

			// Human intervention: pause after every stage for review when enabled.
			// If the stage has its own HumanIntervention(), use that (e.g. clarify
			// questions, deploy approval). Otherwise generate a generic approve point.
			// Skip pausing if the user has already provided input for this stage.
			if o.cfg.Pipeline.EnableIntervention {
				if _, hasInput := state.HumanInputs[stageName]; !hasInput {
					intervention := stage.HumanIntervention()
					if intervention == nil {
						intervention = &pipeline.InterventionPoint{
							StageName: stageName,
							Type:      pipeline.InterventionApprove,
							Message:   fmt.Sprintf("请确认「%s」阶段的执行结果", pipeline.StageLabel(stageName)),
						}
					}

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
					log.Printf("[Orchestrator] 阶段 %s 暂停等待确认", stageName)
					return
				}
			}
		}

		if stageName == "develop" && o.sandboxMgr != nil {
			if err := o.syncFilesToWorkspace(state); err != nil {
				log.Printf("[Orchestrator] file sync warning after develop: %v", err)
			}
		}

		if o.cfg.Pipeline.EnableIntervention && output.RequiresHumanReview {
			if _, hasInput := state.HumanInputs[stageName]; !hasInput {
				intervention := stage.HumanIntervention()
				if intervention == nil {
					intervention = &pipeline.InterventionPoint{
						StageName: stageName,
						Type:      pipeline.InterventionApprove,
						Message:   fmt.Sprintf("Review the %s stage result before continuing.", pipeline.StageLabel(stageName)),
					}
				}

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
				log.Printf("[Orchestrator] stage %s paused for review", stageName)
				return
			}
		}
	}

	// Pipeline completed -- check if fix loop was exhausted with validation failures.
	log.Printf("[Orchestrator] ====== 流水线全部阶段执行完毕 ======")

	if fixLoopExhausted {
		log.Printf("[Orchestrator] 警告: 修复循环已耗尽，构建/测试仍然失败")
		log.Printf("[Orchestrator] 跳过文件同步（校验未通过）")
		state.Status = pipeline.StatusFailed
		state.Error = fmt.Sprintf("fix loop exhausted after %d retries: build/test validation failed", fixLoop.MaxIterations)
		state.UpdatedAt = time.Now()
		o.store.Save(state)
		o.emit(PipelineEvent{
			Type:       "pipeline_failed",
			PipelineID: state.ID,
			Stage:      state.CurrentStage,
			Data:       state,
			Timestamp:  time.Now(),
		})
		return
	}

	// Normal completion -- sync modified files from sandbox back to the original workspace.
	if o.sandboxMgr != nil {
		if err := o.syncFilesToWorkspace(state); err != nil {
			log.Printf("[Orchestrator] 文件同步警告: %v", err)
		}
	}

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
// Compacted stages contribute only their summary via _compaction_context.
func buildStageData(outputs map[string]*pipeline.StageOutput) map[string]interface{} {
	data := make(map[string]interface{})
	var compactionSummaries []string

	for name, output := range outputs {
		if output == nil {
			continue
		}

		// Check if this stage has been compacted
		if output.Data != nil {
			if compacted, _ := output.Data["_compacted"].(bool); compacted {
				if summary, ok := output.Data["_compaction_summary"].(string); ok {
					compactionSummaries = append(compactionSummaries, summary)
				}
				data["_"+name+"_result"] = output.Result
				continue
			}
		}

		// Not compacted — merge normally
		if output.Data != nil {
			for k, v := range output.Data {
				data[k] = v
			}
		}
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

	// Merge all compaction summaries into a single context field
	if len(compactionSummaries) > 0 {
		data["_compaction_context"] = strings.Join(compactionSummaries, "\n\n---\n\n")
	}

	return data
}

// workingDirForPipeline returns the sandbox directory for a pipeline, or
// falls back to the global workspace root.
func (o *Orchestrator) workingDirForPipeline(pipelineID string) string {
	if o.sandboxMgr != nil {
		if ws, err := o.sandboxMgr.Get(pipelineID); err == nil {
			return ws.RootPath()
		}
	}
	if o.ws != nil {
		return o.ws.RootPath()
	}
	return ""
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

	// Create permission handler if enabled.
	var permHandler *permission.Handler
	if cfg.Permission.Enabled {
		timeout := time.Duration(cfg.Permission.Timeout) * time.Second
		if timeout <= 0 {
			timeout = 60 * time.Second
		}
		permHandler = permission.NewHandler(timeout)
	}

	// Create orchestrator.
	wsMgr := wsmanager.NewManager(cfg.Storage.PipelineDir)
	orch := New(store, llmClient, ws, cfg, sandboxMgr, wsMgr, permHandler)

	// Wire permission handler OnRequest callback to emit SSE events.
	// Also wire the checker for always-cascade support.
	if permHandler != nil && ws != nil {
		permHandler.SetChecker(ws.PermissionChecker())
		permHandler.OnRequest = func(req *permission.Request) {
			orch.emit(PipelineEvent{
				Type:       "permission_request",
				PipelineID: req.PipelineID,
				Data:       req,
				Timestamp:  time.Now(),
			})
		}
	}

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

// syncFilesToWorkspace copies all modified files from the pipeline's sandbox
// back to the original workspace. This ensures that generated code is not
// stranded in the sandbox but actually applied to the user's project.
func (o *Orchestrator) syncFilesToWorkspace(state *pipeline.PipelineState) error {
	// Get sandbox workspace.
	sandboxWS, err := o.sandboxMgr.Get(state.ID)
	if err != nil {
		return fmt.Errorf("sandbox not found: %w", err)
	}

	// Resolve the original workspace path.
	var targetWS *workspace.Workspace
	if state.WorkspaceID != "" && o.wsMgr != nil {
		if ws := o.wsMgr.Get(state.WorkspaceID); ws != nil {
			targetWS, err = workspace.New(ws.Path)
			if err != nil {
				return fmt.Errorf("cannot access original workspace %s: %w", ws.Path, err)
			}
		}
	}
	if targetWS == nil {
		// Fall back to the global workspace.
		targetWS = o.ws
	}
	if targetWS == nil {
		return fmt.Errorf("no target workspace available for sync")
	}

	// Collect all FilesModified from every completed stage.
	modifiedFiles := make(map[string]bool)
	for _, output := range state.StageOutputs {
		if output == nil {
			continue
		}
		for _, f := range output.FilesModified {
			modifiedFiles[f] = true
		}
	}

	if len(modifiedFiles) == 0 {
		log.Printf("[Orchestrator] 没有需要同步的文件")
		return nil
	}

	log.Printf("[Orchestrator] 开始同步 %d 个文件到源工作空间: %s", len(modifiedFiles), targetWS.RootPath())

	var errors []string
	for path := range modifiedFiles {
		result, err := sandboxWS.ReadFile(path)
		if err != nil {
			errors = append(errors, fmt.Sprintf("%s: 从沙盒读取失败: %v", path, err))
			continue
		}

		if err := targetWS.WriteFile(path, []byte(result.Content)); err != nil {
			errors = append(errors, fmt.Sprintf("%s: 写入源工作空间失败: %v", path, err))
			continue
		}

		log.Printf("[Orchestrator] 已同步: %s (%d bytes)", path, result.Size)
	}

	if len(errors) > 0 {
		return fmt.Errorf("sync errors: %s", strings.Join(errors, "; "))
	}

	log.Printf("[Orchestrator] 文件同步完成: %d 个文件已写入 %s", len(modifiedFiles), targetWS.RootPath())
	return nil
}

// initContextWindow detects the model's context window size via API query
// with fallbacks to local lookup table and config override.
func (o *Orchestrator) initContextWindow() {
	defaultWindow := 128000
	if o.cfg.Context.Compaction.ContextWindowOverride > 0 {
		defaultWindow = o.cfg.Context.Compaction.ContextWindowOverride
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	o.contextWindow = o.llm.FetchModelContextWindow(ctx, defaultWindow)
	log.Printf("[Orchestrator] 模型上下文窗口: %d tokens", o.contextWindow)
}

// compactStages performs context compaction on the pipeline state.
// It selects old stages (head) for LLM-driven summarisation while preserving
// the most recent stages (tail) verbatim.
func (o *Orchestrator) compactStages(ctx context.Context, state *pipeline.PipelineState, stageOrder []string) error {
	o.compactionMu.Lock()
	defer o.compactionMu.Unlock()

	cfg := o.cfg.Context.Compaction

	// 1. Collect completed stages in execution order.
	completedStages := make([]string, 0, len(stageOrder))
	for _, name := range stageOrder {
		if _, ok := state.StageOutputs[name]; ok {
			completedStages = append(completedStages, name)
		}
	}

	// 2. Select head/tail split.
	head, _ := pipeline.Select(state.StageOutputs, completedStages, cfg.TailStages)
	if len(head) == 0 {
		log.Printf("[Orchestrator] 无可压缩的阶段")
		return nil
	}

	log.Printf("[Orchestrator] 压缩阶段: head=%v, tail_stages=%d", head, cfg.TailStages)

	// 3. Find previous summary for incremental update.
	previousSummary := ""
	for _, name := range head {
		if out, ok := state.StageOutputs[name]; ok && out.Data != nil {
			if compacted, _ := out.Data["_compacted"].(bool); compacted {
				if summary, sOk := out.Data["_compaction_summary"].(string); sOk && summary != "" {
					previousSummary = summary
					break
				}
			}
		}
	}

	// 4. LLM-driven summarisation.
	summary, err := pipeline.CompactStages(ctx, o.llm, state.StageOutputs, head, previousSummary)
	if err != nil {
		return fmt.Errorf("compaction failed: %w", err)
	}

	// 5. Replace head stage Data with summary.
	for _, name := range head {
		out := state.StageOutputs[name]
		out.Data = map[string]interface{}{
			"_compacted":          true,
			"_compaction_summary": summary,
		}
	}

	// 6. Save state.
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	// 7. Notify frontend.
	o.emit(PipelineEvent{
		Type:       "compaction",
		PipelineID: state.ID,
		Data: map[string]string{
			"head_stages": strings.Join(head, ","),
			"summary_len": fmt.Sprintf("%d", len(summary)),
		},
		Timestamp: time.Now(),
	})

	log.Printf("[Orchestrator] 压缩完成: head=%v, summary=%d chars", head, len(summary))
	return nil
}

// compactStagesAdaptive performs context compaction using token-budget-based
// tail selection instead of the fixed-count approach in compactStages.
func (o *Orchestrator) compactStagesAdaptive(ctx context.Context, state *pipeline.PipelineState, stageOrder []string, preserveTokens int) error {
	o.compactionMu.Lock()
	defer o.compactionMu.Unlock()

	// 1. Collect completed stages in execution order.
	completedStages := make([]string, 0, len(stageOrder))
	for _, name := range stageOrder {
		if _, ok := state.StageOutputs[name]; ok {
			completedStages = append(completedStages, name)
		}
	}

	// 2. Select head/tail split using token budget.
	head, _ := pipeline.SelectByTokenBudget(state.StageOutputs, completedStages, preserveTokens)
	if len(head) == 0 {
		log.Printf("[Orchestrator] 无可压缩的阶段 (preserve_budget=%d)", preserveTokens)
		return nil
	}

	log.Printf("[Orchestrator] 自适应压缩: head=%v, preserve_budget=%d", head, preserveTokens)

	// 3. Find previous summary for incremental update.
	previousSummary := ""
	for _, name := range head {
		if out, ok := state.StageOutputs[name]; ok && out.Data != nil {
			if compacted, _ := out.Data["_compacted"].(bool); compacted {
				if summary, sOk := out.Data["_compaction_summary"].(string); sOk && summary != "" {
					previousSummary = summary
					break
				}
			}
		}
	}

	// 4. LLM-driven summarisation.
	summary, err := pipeline.CompactStages(ctx, o.llm, state.StageOutputs, head, previousSummary)
	if err != nil {
		return fmt.Errorf("compaction failed: %w", err)
	}

	// 5. Replace head stage Data with summary.
	for _, name := range head {
		out := state.StageOutputs[name]
		out.Data = map[string]interface{}{
			"_compacted":          true,
			"_compaction_summary": summary,
		}
	}

	// 6. Save state.
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	// 7. Notify frontend.
	o.emit(PipelineEvent{
		Type:       "compaction",
		PipelineID: state.ID,
		Data: map[string]string{
			"head_stages":    strings.Join(head, ","),
			"summary_len":    fmt.Sprintf("%d", len(summary)),
			"preserve_tokens": fmt.Sprintf("%d", preserveTokens),
			"method":         "adaptive",
		},
		Timestamp: time.Now(),
	})

	log.Printf("[Orchestrator] 自适应压缩完成: head=%v, summary=%d chars", head, len(summary))
	return nil
}
