package orchestrator

import (
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	gitpkg "github.com/super-individual/backend/internal/git"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/pipeline"
	"github.com/super-individual/backend/internal/sandbox"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/storage"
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

// PipelineStore defines the interface for pipeline state persistence.
// Both the file-based pipeline.PipelineStore and the SQLite-backed
// storage.PipelineDBStore satisfy this interface.
type PipelineStore interface {
	Save(state *pipeline.PipelineState) error
	Load(id string) (*pipeline.PipelineState, error)
	List() ([]*pipeline.PipelineState, error)
	Delete(id string) error
}

// MetricsStore defines the interface for metrics persistence.
type MetricsStore interface {
	Record(record *pipeline.MetricsRecord)
	Get(pipelineID string) (*pipeline.MetricsRecord, bool)
	List() []*pipeline.MetricsRecord
	Summary() *pipeline.MetricsSummary
}

// WorkspaceManager defines the interface for workspace CRUD.
type WorkspaceManager interface {
	Create(name, path string) *wsmanager.Workspace
	List() []*wsmanager.Workspace
	Get(id string) *wsmanager.Workspace
	Delete(id string)
}

// Orchestrator manages pipeline execution lifecycle.
type Orchestrator struct {
	store        PipelineStore
	llm          *llm.Client
	defaultModel *eino.GLMChatModel
	ws           *workspace.Workspace
	cfg          *config.Config
	stages       map[string]pipeline.Stage
	skills       *skill.Registry
	sandboxMgr   *sandbox.Manager
	wsMgr        WorkspaceManager
	permHandler  *permission.Handler
	metrics      MetricsStore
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
func New(store PipelineStore, llmClient *llm.Client, ws *workspace.Workspace, cfg *config.Config, sandboxMgr *sandbox.Manager, wsMgr WorkspaceManager, permHandler *permission.Handler, metricsStore MetricsStore) *Orchestrator {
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
		metrics:      metricsStore,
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
// factory registry and skill YAML ordering.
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

	// Get ordered stage names from skill YAML metadata (preferred)
	// or fall back to Go-registered factories.
	var stageNames []string
	if o.skills != nil {
		stageNames = pipeline.RegisteredStageNamesSorted(o.skills)
	}
	if len(stageNames) == 0 {
		stageNames = pipeline.RegisteredStageNames()
	}

	for _, name := range stageNames {
		stage, ok := pipeline.CreateStage(name, pipeline.StageDeps{
			LLM:   o.llm,
			WS:    o.ws,
			Cfg:   o.cfg,
			Skill: lookupSkill(name),
		})
		if !ok {
			log.Printf("[Orchestrator] no factory registered for stage %q, skipping", name)
			continue
		}
		o.stages[name] = stage
	}
}

// emit sends an event to the configured consumer and all subscribers.
func (o *Orchestrator) emit(event PipelineEvent) {
	// Skip verbose logging for high-frequency stream events to reduce log noise.
	// stage_stream events fire per LLM chunk (often 100+ per stage) and don't need
	// individual log lines; the meaningful progress is logged by the stages themselves.
	switch event.Type {
	case "stage_stream":
		// Forward silently; stage_start/stage_complete handle the lifecycle logging.
	default:
		log.Printf("[Orchestrator] event: type=%s, pipeline=%s, stage=%s",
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
	o.recordMetrics(state)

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
// A failed pipeline can be resumed if human input has been injected 闂?this
// handles the case where the pipeline failed (e.g., LLM timeout) before the
// user could respond to an intervention prompt.
func (o *Orchestrator) Resume(ctx context.Context, pipelineID string) error {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return fmt.Errorf("pipeline not found: %w", err)
	}
	// If pipeline is already running, the resume is a no-op 闂?likely a race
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
		log.Printf("[Orchestrator] resuming failed pipeline: id=%s", pipelineID)
		state.Error = ""
	}

	// If the current intervention received substantive feedback, re-execute
	// that stage. A plain approval should continue downstream without replaying
	// already accepted output. Deploy approval is handled by executeDeployCommit.
	if answer := strings.TrimSpace(state.HumanInputs[state.CurrentStage]); answer != "" {
		if _, exists := state.StageOutputs[state.CurrentStage]; exists && !isApprovalInput(answer) {
			log.Printf("[Orchestrator] replaying stage %s after substantive human input", state.CurrentStage)
			delete(state.StageOutputs, state.CurrentStage)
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
	if state.Status == pipeline.StatusRunning {
		return fmt.Errorf("pipeline is running; wait for a pause before injecting input")
	}

	state.HumanInputs[stage] = input
	state.UpdatedAt = time.Now()
	return o.store.Save(state)
}

// ReplayFromStage clears downstream outputs and resumes execution from stage.
func (o *Orchestrator) ReplayFromStage(ctx context.Context, pipelineID, stage, input string) (*pipeline.PipelineState, error) {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return nil, fmt.Errorf("pipeline not found: %w", err)
	}
	if stage == "" {
		return nil, fmt.Errorf("stage is required")
	}
	stageIdx := -1
	for i, name := range state.ActiveStages {
		if name == stage {
			stageIdx = i
			break
		}
	}
	if stageIdx < 0 {
		return nil, fmt.Errorf("stage %s is not active in pipeline", stage)
	}
	cleared := pipeline.ClearOutputsFromStage(state.StageOutputs, state.ActiveStages, stage)
	if input != "" {
		state.HumanInputs[stage] = input
	}
	state.CurrentStage = stage
	state.Status = pipeline.StatusRunning
	state.Error = ""
	state.ReplayEvents = append(state.ReplayEvents, pipeline.ReplayEvent{
		Stage:         stage,
		Input:         input,
		ClearedStages: cleared,
		CreatedAt:     time.Now(),
	})
	state.UpdatedAt = time.Now()
	if err := o.store.Save(state); err != nil {
		return nil, err
	}

	pipelineCtx, cancel := context.WithCancel(context.Background())
	o.mu.Lock()
	o.running[state.ID] = cancel
	o.mu.Unlock()
	go o.run(pipelineCtx, state)
	return state, nil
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
	if err := o.store.Save(state); err != nil {
		return err
	}
	o.recordMetrics(state)
	o.emit(PipelineEvent{
		Type:       "pipeline_aborted",
		PipelineID: state.ID,
		Stage:      state.CurrentStage,
		Data:       state,
		Timestamp:  time.Now(),
	})
	return nil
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

// DeleteByWorkspace removes every pipeline belonging to a workspace (and each
// one's sandbox), so deleting a workspace also clears its chat records. Without
// this, the workspace's pipelines linger as orphans and can resurface if a
// workspace with the same id is ever recreated.
func (o *Orchestrator) DeleteByWorkspace(workspaceID string) error {
	pipelines, err := o.ListByWorkspace(workspaceID)
	if err != nil {
		return err
	}
	for _, p := range pipelines {
		if p == nil {
			continue
		}
		_ = o.Delete(p.ID)
	}
	return nil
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

// ReadWorkspaceFileHEAD returns the content of relPath as it exists at HEAD in
// the pipeline's sandbox git repo — the stable pre-change baseline. This is
// independent of the working-tree state, so it remains correct after the
// develop stage has already written the modified content to disk.
//
// exists is false (with empty content) when the path is not tracked at HEAD
// (a brand-new file) or git is unavailable; callers render such files as
// "added". A non-nil err signals a real failure (sandbox missing, etc.).
func (o *Orchestrator) ReadWorkspaceFileHEAD(pipelineID, relPath string) (content string, exists bool, err error) {
	if o.sandboxMgr == nil {
		return "", false, fmt.Errorf("sandbox not available")
	}
	ws, err := o.sandboxMgr.Get(pipelineID)
	if err != nil {
		return "", false, fmt.Errorf("sandbox not found: %w", err)
	}
	if ws == nil {
		return "", false, fmt.Errorf("sandbox workspace is nil")
	}
	gc, err := gitpkg.NewClient(ws.RootPath())
	if err != nil {
		return "", false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, gerr := gc.ShowBlob(ctx, "HEAD", relPath)
	if gerr != nil {
		// Not present at HEAD (new file) or git unavailable: no baseline.
		return "", false, nil
	}
	return out, true, nil
}

// ListSkills returns stage and pattern skills for UI inspection.
func (o *Orchestrator) ListSkills() map[string]interface{} {
	result := map[string]interface{}{
		"stage_skills":   []interface{}{},
		"pattern_skills": []interface{}{},
	}
	if o.skills == nil {
		return result
	}
	result["stage_skills"] = o.skills.List()
	result["pattern_skills"] = o.skills.ListPatterns()
	return result
}

// KnowledgeRecall returns recall hits for a pipeline's current requirement.
func (o *Orchestrator) KnowledgeRecall(pipelineID string) ([]pipeline.KnowledgeHit, error) {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return nil, err
	}
	ws := o.workspaceForPipeline(state)
	if ws == nil {
		return nil, fmt.Errorf("workspace not available")
	}
	data := buildStageData(state.StageOutputs)
	req := pipeline.ExtractString(data, "user_story")
	if req == "" {
		req = state.Input
	}
	return pipeline.RecallKnowledge(ws, req, 5), nil
}

// CrossStackFacts scans cross-stack facts for a pipeline workspace.
func (o *Orchestrator) CrossStackFacts(pipelineID string) (*pipeline.CrossStackFacts, error) {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return nil, err
	}
	ws := o.workspaceForPipeline(state)
	if ws == nil {
		return nil, fmt.Errorf("workspace not available")
	}
	return pipeline.NewCrossStackScanner(ws).Scan()
}

// Report returns the run report for a pipeline.
func (o *Orchestrator) Report(pipelineID string) (*workspace.ReadResult, error) {
	state, err := o.store.Load(pipelineID)
	if err != nil {
		return nil, err
	}
	ws := o.workspaceForPipeline(state)
	if ws == nil {
		return nil, fmt.Errorf("workspace not available")
	}
	return ws.ReadFile(fmt.Sprintf(".super-individual/runs/%s/run-report.md", pipelineID))
}

// run executes the pipeline stages in order.
func (o *Orchestrator) run(ctx context.Context, state *pipeline.PipelineState) {
	log.Printf("[Orchestrator] ====== pipeline run start ======")
	log.Printf("[Orchestrator] Pipeline ID: %s", state.ID)
	log.Printf("[Orchestrator] user input: %s", pipeline.TruncateString(state.Input, 200))

	defer func() {
		o.mu.Lock()
		delete(o.running, state.ID)
		o.mu.Unlock()
		log.Printf("[Orchestrator] pipeline goroutine exit: id=%s, status=%s", state.ID, state.Status)
	}()

	// Determine active stages. Always reorder by skill YAML order so that
	// legacy pipelines persisted with alphabetical (or otherwise wrong) order
	// are corrected at runtime. This prevents stages like `deploy` from
	// executing before `design`/`develop`/`generate`.
	activeStages := pipeline.ReorderStagesByRegistry(state.ActiveStages, o.skills)
	if len(activeStages) == 0 {
		activeStages = pipeline.StageNamesFromRegistry(o.skills)
	}
	if !pipeline.EqualStringSlices(state.ActiveStages, activeStages) {
		log.Printf("[Orchestrator] active stages reordered from %v to %v", state.ActiveStages, activeStages)
		state.ActiveStages = activeStages
		o.store.Save(state)
	}
	log.Printf("[Orchestrator] active stages: %v", activeStages)

	// Keep legacy fix-loop state inert. Build/test failures are now stage
	// outputs for the LLM/user to inspect rather than automatic rewind triggers.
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
	log.Printf("[Orchestrator] starting from stage index %d of %d", startIdx, len(activeStages))

	for i := startIdx; i < len(activeStages); i++ {
		select {
		case <-ctx.Done():
			log.Printf("[Orchestrator] context canceled, aborting pipeline")
			state.UpdatedAt = time.Now()
			o.store.Save(state)
			o.recordMetrics(state)
			o.emit(PipelineEvent{
				Type:       "pipeline_aborted",
				PipelineID: state.ID,
				Stage:      state.CurrentStage,
				Data:       state,
				Timestamp:  time.Now(),
			})
			return
		default:
		}

		stageName := activeStages[i]
		stageStartTime := time.Now()

		log.Printf("[Orchestrator] ====== stage [%d/%d]: %s start ======", i+1, len(activeStages), stageName)

		stage, ok := o.stages[stageName]
		if !ok {
			log.Printf("[Orchestrator] unknown stage: %s", stageName)
			o.failPipeline(state, fmt.Sprintf("unknown stage: %s", stageName))
			return
		}

		// Resolve pipeline-specific workspace from sandbox.
		var pipelineWS *workspace.Workspace
		if o.sandboxMgr != nil {
			if ws, err := o.sandboxMgr.Get(state.ID); err == nil {
				pipelineWS = ws
				log.Printf("[Orchestrator] using sandbox workspace: %s", ws.RootPath())
			}
		}
		if pipelineWS == nil {
			pipelineWS = o.ws
			log.Printf("[Orchestrator] using global workspace")
		}

		// Build workspace context for coordination
		workspaceContext := ""
		if state.WorkspaceID != "" && stageName == "coordinate" {
			workspaceContext = o.buildWorkspaceContext(state.WorkspaceID, state.ID)
			log.Printf("[Orchestrator] workspace coordination context: %d chars", len(workspaceContext))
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

		stageData := buildStageData(state.StageOutputs)
		o.enrichStageData(state, pipelineWS, stageData)

		stageInput := &pipeline.StageInput{
			UserInput:        state.Input,
			StageData:        stageData,
			WorkingDir:       o.workingDirForPipeline(state.ID),
			HumanInputs:      state.HumanInputs,
			Workspace:        pipelineWS,
			WorkspaceContext: workspaceContext,
			StreamCallback:   streamCb,
			PermHandler:      o.permHandler,
			PipelineID:       state.ID,
			UseAgent:         o.cfg.Pipeline.UseAgent,
		}

		log.Printf("[Orchestrator] stage input ready: working_dir=%s, prev_stages=%d",
			stageInput.WorkingDir, len(state.StageOutputs))

		// Emit stage_start event.
		state.CurrentStage = stageName
		state.Status = pipeline.StatusRunning
		state.UpdatedAt = time.Now()
		o.store.Save(state)
		o.recordMetrics(state)

		o.emit(PipelineEvent{
			Type:       "stage_start",
			PipelineID: state.ID,
			Stage:      stageName,
			Data:       map[string]string{"label": pipeline.StageLabel(stageName)},
			Timestamp:  time.Now(),
		})

		// Execute stage.
		log.Printf("[Orchestrator] stage %s: calling Process()", stageName)
		output, err := stage.Process(ctx, stageInput)
		stageElapsed := time.Since(stageStartTime)

		if err != nil {
			log.Printf("[Orchestrator] stage %s failed (elapsed %s): %v", stageName, stageElapsed, err)
			if ctx.Err() != nil {
				state.Status = pipeline.StatusAborted
				state.UpdatedAt = time.Now()
				o.store.Save(state)
				o.recordMetrics(state)
				o.emit(PipelineEvent{
					Type:       "pipeline_aborted",
					PipelineID: state.ID,
					Stage:      stageName,
					Data:       state,
					Timestamp:  time.Now(),
				})
				return
			}
			o.failPipeline(state, fmt.Sprintf("stage %s failed: %v", stageName, err))
			return
		}

		log.Printf("[Orchestrator] stage %s completed (elapsed %s): result=%s, confidence=%.2f",
			stageName, stageElapsed, pipeline.TruncateString(output.Result, 100), output.Confidence)

		if output.Data == nil {
			output.Data = make(map[string]interface{})
		}
		output.Data["_stage_duration_ms"] = stageElapsed.Milliseconds()

		// Save output.
		state.StageOutputs[stageName] = output
		state.UpdatedAt = time.Now()
		o.store.Save(state)
		o.recordMetrics(state)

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
				log.Printf("[Orchestrator] context overflow (%d tokens, window %d), triggering compaction", overflowTokens, o.contextWindow)
				preserveTokens := pipeline.PreserveRecentTokens(
					o.contextWindow,
					o.cfg.Context.Compaction.Buffer,
					o.cfg.Context.Compaction.PreserveRecentTokens,
				)
				if err := o.compactStagesAdaptive(ctx, state, activeStages, preserveTokens); err != nil {
					log.Printf("[Orchestrator] compaction failed: %v; continuing with original context", err)
				}
			}
		}

		// After clarify, reassess complexity. We do not gate on
		// len(activeStages) because a replay of clarify in an already-shrunk
		// pipeline (e.g. analysis mode → user clarifies differently) must be
		// able to expand the stage list back out. The equality check below
		// already handles the no-op case.
		if stageName == "clarify" {
			complexity := pipeline.AssessComplexity(output)
			newStages := pipeline.GetActiveStagesFromSkills(o.skills, complexity)
			// Apply new stages whenever they differ in content OR order.
			// Length-only comparison misses the case where the filter returns
			// the same set but in canonical order (which is the fix we want
			// to apply to alphabetically-persisted legacy state).
			if !pipeline.EqualStringSlices(newStages, activeStages) {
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

		// Develop write failures are fixable generation failures. Rewind before
		// test/review so bad generated paths do not reach final workspace sync.
		if stageName == "develop" && o.cfg.Pipeline.EnableFixLoop {
			if failureMsg, failed := developFailureMessage(output); failed && fixLoop.ShouldRetry() {
				fixLoop.RecordAttempt(failureMsg, "retrying from generate stage after write failure")
				state.FixLoopCount = fixLoop.CurrentIteration
				if output.Data != nil {
					output.Data["fix_loop_state"] = map[string]interface{}{
						"max_iterations":    fixLoop.MaxIterations,
						"current_iteration": fixLoop.CurrentIteration,
						"last_error":        fixLoop.LastError,
						"last_fix":          fixLoop.LastFix,
					}
				}
				o.store.Save(state)
				if rewindToStage(activeStages, "generate", &i) {
					continue
				}
				log.Printf("[Orchestrator] develop fix-loop wanted to rewind to generate but it is not in activeStages=%v; skipping retry",
					activeStages)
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

				// Rewind to generate so the next iteration of the outer loop
				// (which does `i++`) lands on generate. If generate is not in
				// the active stage list (e.g. read-only analysis flow that
				// somehow reached test), we cannot rewind; log loudly and skip
				// the retry so we don't silently progress past a real failure.
				if !rewindToStage(activeStages, "generate", &i) {
					log.Printf("[Orchestrator] fix-loop wanted to rewind to generate but it is not in activeStages=%v; skipping retry",
						activeStages)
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
							Message:   fmt.Sprintf("请确认「%s」阶段的执行结果。", pipeline.StageLabel(stageName)),
						}
					}

					state.Status = pipeline.StatusPaused
					state.UpdatedAt = time.Now()
					o.store.Save(state)
					o.recordMetrics(state)

					o.emit(PipelineEvent{
						Type:       "stage_paused",
						PipelineID: state.ID,
						Stage:      stageName,
						Data:       intervention,
						Timestamp:  time.Now(),
					})
					log.Printf("[Orchestrator] stage %s paused for confirmation", stageName)
					return
				}
			}
		}

		if o.cfg.Pipeline.EnableIntervention && output.RequiresHumanReview {
			if stageName == "deploy" && output.Data != nil {
				if deployBlocked, _ := output.Data["deploy_blocked"].(bool); deployBlocked {
					intervention := &pipeline.InterventionPoint{
						StageName: "deploy",
						Type:      pipeline.InterventionInput,
						Message:   "Lint 或测试未通过，部署已被阻止。请修复检查项后从测试阶段重放。",
						Data:      output.Data,
					}
					state.Status = pipeline.StatusPaused
					state.UpdatedAt = time.Now()
					o.store.Save(state)
					o.recordMetrics(state)
					o.emit(PipelineEvent{
						Type:       "stage_paused",
						PipelineID: state.ID,
						Stage:      stageName,
						Data:       intervention,
						Timestamp:  time.Now(),
					})
					log.Printf("[Orchestrator] deploy paused because validation is blocked")
					return
				}
				if setupRequired, _ := output.Data["git_setup_required"].(bool); setupRequired {
					intervention := &pipeline.InterventionPoint{
						StageName: "deploy",
						Type:      pipeline.InterventionInput,
						Message:   "缺少 Git origin 远端。请在下方输入 GitHub 仓库 URL，或输入 local-only 仅创建本地提交。",
						Data:      output.Data,
					}
					state.Status = pipeline.StatusPaused
					state.UpdatedAt = time.Now()
					o.store.Save(state)
					o.recordMetrics(state)
					o.emit(PipelineEvent{
						Type:       "stage_paused",
						PipelineID: state.ID,
						Stage:      stageName,
						Data:       intervention,
						Timestamp:  time.Now(),
					})
					log.Printf("[Orchestrator] deploy paused for git setup")
					return
				}
			}

			if _, hasInput := state.HumanInputs[stageName]; !hasInput {
				intervention := stage.HumanIntervention()
				if intervention == nil {
					intervention = &pipeline.InterventionPoint{
						StageName: stageName,
						Type:      pipeline.InterventionApprove,
						Message:   fmt.Sprintf("请在继续之前审查「%s」阶段的执行结果。", pipeline.StageLabel(stageName)),
					}
				}

				state.Status = pipeline.StatusPaused
				state.UpdatedAt = time.Now()
				o.store.Save(state)
				o.recordMetrics(state)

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

		// Deploy stage approved: perform git commit + push + PR.
		if stageName == "deploy" {
			o.executeDeployCommit(ctx, state, output)
		}
	}

	// Pipeline completed -- check if fix loop was exhausted with validation failures.
	log.Printf("[Orchestrator] ====== all pipeline stages complete ======")

	// Normal completion -- sync modified files from sandbox back to the original workspace.
	// Files remain in the sandbox until the full test/review/deploy sequence finishes.
	if o.sandboxMgr != nil {
		if err := o.syncFilesToWorkspace(state); err != nil {
			log.Printf("[Orchestrator] file sync failed: %v", err)
			o.failPipeline(state, fmt.Sprintf("file sync failed: %v", err))
			return
		}
	}

	state.Status = pipeline.StatusCompleted
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	// Record metrics for observability.
	o.recordMetrics(state)
	o.writeRunReport(state)

	log.Printf("[Orchestrator] pipeline completed: id=%s, stages=%d", state.ID, len(state.StageOutputs))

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

	// Record metrics even for failed pipelines.
	o.recordMetrics(state)
	o.writeRunReport(state)

	o.emit(PipelineEvent{
		Type:       "pipeline_failed",
		PipelineID: state.ID,
		Stage:      state.CurrentStage,
		Data:       map[string]string{"error": errMsg},
		Timestamp:  time.Now(),
	})
}

// enrichStageData injects reusable context discovered from skills, knowledge,
// and cross-stack facts into every stage input.
func (o *Orchestrator) enrichStageData(state *pipeline.PipelineState, ws *workspace.Workspace, data map[string]interface{}) {
	if state == nil || data == nil {
		return
	}
	requirement := pipeline.ExtractString(data, "user_story")
	if requirement == "" {
		requirement = state.Input
	}
	complexity := pipeline.ExtractString(data, "complexity")
	if o.skills != nil {
		matches := o.skills.MatchPatterns(requirement, complexity)
		if len(matches) > 0 {
			names := make([]string, 0, len(matches))
			for _, m := range matches {
				names = append(names, m.Name)
			}
			data["matched_pattern_skills"] = names
			data["_pattern_skill_context"] = skill.PatternContext(matches)
		}
	}
	if hits := pipeline.RecallKnowledge(ws, requirement, 3); len(hits) > 0 {
		data["knowledge_recall_hits"] = hits
		data["_knowledge_recall_context"] = pipeline.KnowledgeHitsContext(hits)
	}
	if facts, err := pipeline.NewCrossStackScanner(ws).Scan(); err == nil && facts != nil {
		data["crossstack_facts"] = facts
		data["crossstack_facts_summary"] = facts.Summary
		data["_crossstack_facts_context"] = facts.PromptContext(6000)
	}
}

func isApprovalInput(input string) bool {
	normalized := strings.ToLower(strings.TrimSpace(input))
	switch normalized {
	case "approved", "approve", "ok", "yes", "y", "agree", "confirm", "continue":
		return true
	default:
		return false
	}
}

func rewindToStage(activeStages []string, target string, index *int) bool {
	for j, s := range activeStages {
		if s == target {
			*index = j - 1
			return true
		}
	}
	return false
}

func developFailureMessage(output *pipeline.StageOutput) (string, bool) {
	if output == nil || output.Data == nil {
		return "", false
	}
	failures := pipeline.ExtractStringSlice(output.Data, "failure_files")
	if len(failures) == 0 {
		return "", false
	}
	errors := pipeline.ExtractStringSlice(output.Data, "errors")
	msg := fmt.Sprintf("develop failed to write %d file(s): %s", len(failures), strings.Join(failures, ", "))
	if len(errors) > 0 {
		msg += "\n" + strings.Join(errors, "\n")
	}
	return msg, true
}

// buildStageData flattens all stage outputs into a single map.
// Each stage's Data fields are merged at the top level so downstream
// stages can read "user_story", "success_files", etc. directly.
// Compacted stages contribute only their summary via _compaction_context.
func buildStageData(outputs map[string]*pipeline.StageOutput) map[string]interface{} {
	data := make(map[string]interface{})
	var compactionSummaries []string

	names := make([]string, 0, len(outputs))
	for name := range outputs {
		names = append(names, name)
	}
	order := make(map[string]int)
	for idx, name := range pipeline.StageNames() {
		order[name] = idx
	}
	sort.Slice(names, func(i, j int) bool {
		oi, okI := order[names[i]]
		oj, okJ := order[names[j]]
		if okI && okJ {
			return oi < oj
		}
		if okI {
			return true
		}
		if okJ {
			return false
		}
		return names[i] < names[j]
	})

	for _, name := range names {
		output := outputs[name]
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

		// Not compacted 闂?merge normally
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
			data["test_passed_count"] = output.TestResults.Passed
			data["test_failed_count"] = output.TestResults.Failed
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

func (o *Orchestrator) workspaceForPipeline(state *pipeline.PipelineState) *workspace.Workspace {
	if state == nil {
		return nil
	}
	if o.sandboxMgr != nil {
		if ws, err := o.sandboxMgr.Get(state.ID); err == nil {
			return ws
		}
	}
	if state.WorkspaceID != "" && o.wsMgr != nil {
		if meta := o.wsMgr.Get(state.WorkspaceID); meta != nil {
			if ws, err := workspace.New(meta.Path); err == nil {
				return ws
			}
		}
	}
	return o.ws
}

func (o *Orchestrator) writeRunReport(state *pipeline.PipelineState) {
	ws := o.workspaceForPipeline(state)
	if ws == nil {
		log.Printf("[Orchestrator] Run report skipped: workspace unavailable")
		return
	}
	var metrics *pipeline.MetricsRecord
	if o.metrics != nil {
		if m, ok := o.metrics.Get(state.ID); ok {
			metrics = m
		}
	}
	summary, err := pipeline.WriteRunReport(ws, state, metrics)
	if err != nil {
		log.Printf("[Orchestrator] Run report failed: %v", err)
		return
	}
	log.Printf("[Orchestrator] Run report generated: %s", summary.Path)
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
func NewOrchestratorFromConfig(cfg *config.Config) (*Orchestrator, PipelineStore, WorkspaceManager, MetricsStore, error) {
	// Create LLM client.
	llmClient := llm.NewClient(
		cfg.Model.APIKey,
		cfg.Model.Model,
		cfg.Model.BaseURL,
		cfg.Model.MaxTokens,
		cfg.Model.Temperature,
	)
	// Apply configurable HTTP timeouts (config values are in seconds; 0 keeps
	// the client defaults). Reasoning models such as GLM-4.x need a long header
	// timeout, especially for non-streaming stages whose headers only arrive
	// once generation is complete.
	llmClient.SetTimeouts(
		time.Duration(cfg.Model.RequestTimeout)*time.Second,
		time.Duration(cfg.Model.HeaderTimeout)*time.Second,
	)

	// Create workspace if root exists.
	var ws *workspace.Workspace
	if info, err := os.Stat(cfg.Workspace.Root); err == nil && info.IsDir() {
		ws, _ = workspace.New(cfg.Workspace.Root)
	}

	// Open SQLite database.
	dbPath := cfg.Storage.KnowledgeDB
	if dbPath == "" {
		dbPath = "./data/knowledge.db"
	}
	db, err := storage.Open(dbPath)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Migrate existing data from JSON files (one-time, skips if already done).
	if migrated, err := storage.MigratePipelinesFromFiles(db, cfg.Storage.PipelineDir); err == nil && migrated > 0 {
		log.Printf("[Orchestrator] Migrated %d pipelines from JSON files to SQLite", migrated)
	}
	if migrated, err := storage.MigrateWorkspacesFromJSON(db, cfg.Storage.PipelineDir); err == nil && migrated > 0 {
		log.Printf("[Orchestrator] Migrated %d workspaces from JSON to SQLite", migrated)
	}

	// Create SQLite-backed stores.
	pipelineStore := storage.NewPipelineDBStore(db)
	metricsStore := storage.NewMetricsDBStore(db)
	wsStore := storage.NewWorkspaceDBStore(db)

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

	// Create orchestrator with SQLite-backed stores.
	orch := New(pipelineStore, llmClient, ws, cfg, sandboxMgr, wsStore, permHandler, metricsStore)
	orch.backfillMetrics()

	// Wire permission handler OnRequest callback to emit SSE events.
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

	return orch, pipelineStore, wsStore, metricsStore, nil
}

// BackfillMetrics rebuilds monitoring records from persisted pipeline state.
func (o *Orchestrator) BackfillMetrics() {
	o.backfillMetrics()
}

// backfillMetrics rebuilds monitoring records from persisted pipeline state.
// Older runs may exist in the pipeline table without a matching metrics row,
// especially after migrating from JSON files or before metrics recording was
// enabled for every stage transition.
func (o *Orchestrator) backfillMetrics() {
	if o.metrics == nil || o.store == nil {
		return
	}

	states, err := o.store.List()
	if err != nil {
		log.Printf("[Orchestrator] Metrics backfill skipped: %v", err)
		return
	}

	count := 0
	for _, state := range states {
		if state == nil || state.ID == "" {
			continue
		}
		o.recordMetrics(state)
		count++
	}
	if count > 0 {
		log.Printf("[Orchestrator] Metrics backfilled from %d persisted pipelines", count)
	}
}

// buildWorkspaceContext collects data from other pipelines in the same workspace
// to provide context for coordination checks.
func (o *Orchestrator) buildWorkspaceContext(workspaceID, excludePipelineID string) string {
	allPipelines, err := o.store.List()
	if err != nil {
		return ""
	}

	var context strings.Builder
	context.WriteString("## Active workspace pipelines\n\nThe following pipelines are running or paused in this workspace. Use them to avoid conflicting edits and coordinate related work.\n\n")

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
		taskSummary := "Unknown task"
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

		context.WriteString(fmt.Sprintf("- Task %d: %s\n", count, taskSummary))
		if len(files) > 0 {
			context.WriteString(fmt.Sprintf("  Files: %v\n", files))
		}
		context.WriteString(fmt.Sprintf("  Pipeline ID: %s\n", p.ID))
		context.WriteString(fmt.Sprintf("  Current stage: %s\n", p.CurrentStage))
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

	// Collect FilesModified only from stages whose outputs reflect files that
	// exist on disk or were confirmed by git. Earlier planning/generation stages
	// may carry intended paths that must not be treated as materialized files.
	modifiedFiles := make(map[string]bool)
	trustedStages := []string{"develop", "deploy", "knowledge"}
	for _, stageName := range trustedStages {
		output := state.StageOutputs[stageName]
		if output == nil {
			continue
		}
		for _, f := range output.FilesModified {
			if cleanPath, ok := pipeline.NormalizeGeneratedPath(f); ok {
				modifiedFiles[cleanPath] = true
			} else {
				log.Printf("[Orchestrator] skipping invalid modified file path during sync: %q", f)
			}
		}
	}

	if len(modifiedFiles) == 0 {
		log.Printf("[Orchestrator] no files to sync")
		return nil
	}

	log.Printf("[Orchestrator] syncing %d files to workspace: %s", len(modifiedFiles), targetWS.RootPath())

	var errors []string
	for path := range modifiedFiles {
		result, err := sandboxWS.ReadFile(path)
		if err != nil {
			errors = append(errors, fmt.Sprintf("%s: failed to read from sandbox: %v", path, err))
			continue
		}

		if err := targetWS.WriteFile(path, []byte(result.Content)); err != nil {
			errors = append(errors, fmt.Sprintf("%s: failed to write to target workspace: %v", path, err))
			continue
		}

		log.Printf("[Orchestrator] synced file: %s (%d bytes)", path, result.Size)
	}

	if len(errors) > 0 {
		return fmt.Errorf("sync errors: %s", strings.Join(errors, "; "))
	}

	log.Printf("[Orchestrator] file sync complete: %d files written to %s", len(modifiedFiles), targetWS.RootPath())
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
	log.Printf("[Orchestrator] model context window: %d tokens", o.contextWindow)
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
		log.Printf("[Orchestrator] no stages available for compaction")
		return nil
	}

	log.Printf("[Orchestrator] compacting stages: head=%v, tail_stages=%d", head, cfg.TailStages)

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

	log.Printf("[Orchestrator] compaction complete: head=%v, summary=%d chars", head, len(summary))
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
		log.Printf("[Orchestrator] no stages available for adaptive compaction (preserve_budget=%d)", preserveTokens)
		return nil
	}

	log.Printf("[Orchestrator] adaptive compaction: head=%v, preserve_budget=%d", head, preserveTokens)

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
			"head_stages":     strings.Join(head, ","),
			"summary_len":     fmt.Sprintf("%d", len(summary)),
			"preserve_tokens": fmt.Sprintf("%d", preserveTokens),
			"method":          "adaptive",
		},
		Timestamp: time.Now(),
	})

	log.Printf("[Orchestrator] adaptive compaction complete: head=%v, summary=%d chars", head, len(summary))
	return nil
}

// recordMetrics builds a MetricsRecord from pipeline state and saves it.
func (o *Orchestrator) recordMetrics(state *pipeline.PipelineState) {
	if o.metrics == nil {
		return
	}

	record := &pipeline.MetricsRecord{
		PipelineID:  state.ID,
		Input:       pipeline.TruncateString(state.Input, 200),
		Status:      string(state.Status),
		CreatedAt:   state.CreatedAt,
		CompletedAt: state.UpdatedAt,
	}
	if record.CompletedAt.IsZero() {
		record.CompletedAt = time.Now()
	}

	// Aggregate per-stage metrics from stage outputs in pipeline order.
	var totalTokens int
	var totalCost float64
	var totalDuration int64

	stageOrder := pipeline.ReorderStagesByRegistry(state.ActiveStages, o.skills)
	if len(stageOrder) == 0 {
		stageOrder = pipeline.StageNamesFromRegistry(o.skills)
	}
	for _, stageName := range stageOrder {
		output := state.StageOutputs[stageName]
		if output == nil {
			continue
		}
		data := output.Data
		if data == nil {
			data = map[string]interface{}{}
		}

		tokens := pipeline.ExtractInt(data, "_tokens")
		modelDurationMs := int64(pipeline.ExtractInt(data, "_duration_ms"))
		stageDurationMs := int64(pipeline.ExtractInt(data, "_stage_duration_ms"))
		durationMs := stageDurationMs
		if durationMs == 0 {
			durationMs = modelDurationMs
		}
		var cost float64
		if v, ok := data["_cost"].(float64); ok {
			cost = v
		}
		modelCalls := pipeline.ExtractInt(data, "_model_calls")

		totalTokens += tokens
		totalCost += cost
		totalDuration += durationMs

		record.Stages = append(record.Stages, pipeline.MetricsStage{
			Stage:      stageName,
			Tokens:     tokens,
			DurationMs: durationMs,
			Cost:       cost,
			ModelCalls: modelCalls,
		})
	}

	record.TotalTokens = totalTokens
	record.TotalCost = totalCost
	record.TotalDuration = totalDuration

	o.metrics.Record(record)
	log.Printf("[Orchestrator] Metrics recorded: pipeline=%s tokens=%d cost=$%.4f duration=%dms",
		state.ID, totalTokens, totalCost, totalDuration)
}

// executeDeployCommit handles git commit, push, and PR creation after deploy approval.
// The user's chosen deploy action is read from HumanInputs to determine what to execute.
func (o *Orchestrator) executeDeployCommit(ctx context.Context, state *pipeline.PipelineState, output *pipeline.StageOutput) {
	if output == nil || output.Data == nil {
		log.Printf("[Orchestrator] Deploy output is nil, skipping commit")
		return
	}
	if ready, _ := output.Data["deploy_ready"].(bool); !ready {
		log.Printf("[Orchestrator] Deploy output is not ready for commit, skipping")
		return
	}

	workingDir := o.workingDirForPipeline(state.ID)
	if workingDir == "" {
		log.Printf("[Orchestrator] No working directory for deploy commit")
		return
	}

	// Get the deploy stage to access Commit/CreatePullRequest methods.
	deployStage, ok := o.stages["deploy"]
	if !ok {
		log.Printf("[Orchestrator] Deploy stage not registered")
		return
	}
	deploy := deployStage.(*pipeline.DeployStage)

	// Extract commit message from deploy output.
	commitMsg, _ := output.Data["commit_message"].(string)
	if commitMsg == "" {
		commitMsg = fmt.Sprintf("feat: automated change via super-individual pipeline %s", state.ID)
	}

	// Determine user's chosen deploy action.
	// Default to commit-push-pr for backward compatibility.
	choice := "commit-push-pr"
	if deployChoice, ok := state.HumanInputs["deploy_choice"]; ok && deployChoice != "" {
		choice = deployChoice
	} else if input, ok := state.HumanInputs["deploy"]; ok {
		switch {
		case input == "approved", input == "":
			choice = "commit-push-pr"
		case strings.Contains(input, "skip"):
			choice = "skip"
		case strings.Contains(input, "commit-only"):
			choice = "commit-only"
		case strings.Contains(input, "commit-push-pr"):
			choice = "commit-push-pr"
		case strings.Contains(input, "commit-push"):
			choice = "commit-push"
		}
	}

	log.Printf("[Orchestrator] Deploy action: %s", choice)

	var commitSHA, branchName string

	switch choice {
	case "skip":
		log.Printf("[Orchestrator] skipping Git operations")
		output.Data["deploy_skipped"] = true
		state.UpdatedAt = time.Now()
		o.store.Save(state)
		o.emit(PipelineEvent{
			Type:       "deploy_skipped",
			PipelineID: state.ID,
			Stage:      "deploy",
			Data:       map[string]string{"message": "User skipped Git operations"},
			Timestamp:  time.Now(),
		})
		return

	case "commit-only":
		var err error
		commitSHA, branchName, err = deploy.CommitOnly(ctx, workingDir, commitMsg, state.ID)
		if err != nil {
			log.Printf("[Orchestrator] Deploy commit-only failed: %v", err)
			o.emit(PipelineEvent{
				Type:       "deploy_commit_failed",
				PipelineID: state.ID,
				Stage:      "deploy",
				Data:       map[string]string{"error": err.Error()},
				Timestamp:  time.Now(),
			})
			return
		}
		log.Printf("[Orchestrator] Deploy committed (local only): sha=%s branch=%s", commitSHA, branchName)

	case "commit-push":
		var err error
		commitSHA, branchName, err = deploy.CommitAndPush(ctx, workingDir, commitMsg, state.ID)
		if err != nil {
			log.Printf("[Orchestrator] Deploy commit-push failed: %v", err)
			o.emit(PipelineEvent{
				Type:       "deploy_commit_failed",
				PipelineID: state.ID,
				Stage:      "deploy",
				Data:       map[string]string{"error": err.Error()},
				Timestamp:  time.Now(),
			})
			return
		}
		log.Printf("[Orchestrator] Deploy committed and pushed: sha=%s branch=%s", commitSHA, branchName)

	default: // "commit-push-pr"
		var err error
		commitSHA, branchName, err = deploy.Commit(ctx, workingDir, commitMsg, state.ID)
		if err != nil {
			log.Printf("[Orchestrator] Deploy commit failed: %v", err)
			o.emit(PipelineEvent{
				Type:       "deploy_commit_failed",
				PipelineID: state.ID,
				Stage:      "deploy",
				Data:       map[string]string{"error": err.Error()},
				Timestamp:  time.Now(),
			})
			return
		}
		log.Printf("[Orchestrator] Deploy committed: sha=%s branch=%s", commitSHA, branchName)

		// Create Pull Request.
		title := fmt.Sprintf("feat: %s", pipeline.TruncateString(state.Input, 80))
		body := commitMsg
		prURL, prErr := deploy.CreatePullRequest(ctx, workingDir, title, body, branchName)
		if prErr != nil {
			log.Printf("[Orchestrator] PR creation failed (non-fatal): %v", prErr)
		}
		if prURL != "" {
			output.Data["pr_url"] = prURL
		}
	}

	// Update deploy stage output.
	output.Data["commit_sha"] = commitSHA
	output.Data["branch"] = branchName
	output.Data["deploy_action"] = choice
	state.UpdatedAt = time.Now()
	o.store.Save(state)

	log.Printf("[Orchestrator] Deploy complete: action=%s sha=%s branch=%s", choice, commitSHA, branchName)
	o.emit(PipelineEvent{
		Type:       "deploy_committed",
		PipelineID: state.ID,
		Stage:      "deploy",
		Data: map[string]string{
			"commit_sha":    commitSHA,
			"branch":        branchName,
			"deploy_action": choice,
			"pr_url":        "",
		},
		Timestamp: time.Now(),
	})
}
