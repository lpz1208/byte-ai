package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/super-individual/backend/internal/orchestrator"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/pipeline"
)

// Router represents the HTTP router with orchestrator and WebSocket support.
type Router struct {
	engine       *gin.Engine
	orchestrator *orchestrator.Orchestrator
	hub          *Hub
	wsMgr        orchestrator.WorkspaceManager
	metrics      orchestrator.MetricsStore
	upgrader     websocket.Upgrader
}

// NewRouter creates a new router wired to the given orchestrator, WebSocket hub, and workspace manager.
func NewRouter(orch *orchestrator.Orchestrator, hub *Hub, wsMgr orchestrator.WorkspaceManager, metricsStore orchestrator.MetricsStore) *Router {
	gin.SetMode(gin.DebugMode) // DebugMode enables colored logs
	engine := gin.New()
	engine.Use(gin.Recovery())
	engine.Use(gin.Logger()) // Use built-in logger with colors
	engine.Use(corsMiddleware())

	r := &Router{
		engine:       engine,
		orchestrator: orch,
		hub:          hub,
		wsMgr:        wsMgr,
		metrics:      metricsStore,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(req *http.Request) bool {
				return true // Allow all origins in development
			},
		},
	}

	r.setupRoutes()
	return r
}

// setupRoutes registers all HTTP and WebSocket routes.
func (r *Router) setupRoutes() {
	// Health check
	r.engine.GET("/healthz", r.healthCheck)

	// API routes
	api := r.engine.Group("/api")
	{
		// Pipeline routes
		pipeline := api.Group("/pipeline")
		{
			pipeline.POST("/start", r.startPipeline)
			pipeline.GET("/status/:id", r.getPipelineStatus)
			pipeline.POST("/input", r.injectInput)
			pipeline.POST("/resume/:id", r.resumePipeline)
			pipeline.POST("/replay", r.replayPipeline)
			pipeline.GET("/list", r.listPipelines)
			pipeline.DELETE("/:id", r.deletePipeline)
			pipeline.POST("/abort/:id", r.abortPipeline)
			pipeline.POST("/permission", r.resolvePermission)
			pipeline.GET("/stream/:id", r.streamPipeline)
			pipeline.GET("/diffs/:id", r.getPipelineDiffs)
		}

		// Workspace routes
		ws := api.Group("/workspace")
		{
			ws.GET("/files/:id", r.listWorkspaceFiles)
			ws.GET("/file/:id/*path", r.readWorkspaceFile)
			ws.POST("/open/:id", r.openWorkspace)
			ws.POST("/create", r.createWorkspace)
			ws.GET("/list", r.listWorkspaces)
			ws.DELETE("/:id", r.deleteWorkspace)
			ws.GET("/browse", r.browseDir)
		}

		// Chat API
		api.POST("/chat", r.chatHandler)

		api.GET("/skills", r.listSkills)

		knowledge := api.Group("/knowledge")
		{
			knowledge.GET("/recall/:id", r.getKnowledgeRecall)
		}

		crossstack := api.Group("/crossstack")
		{
			crossstack.GET("/facts/:id", r.getCrossStackFacts)
		}

		reports := api.Group("/reports")
		{
			reports.GET("/:id", r.getRunReport)
		}

		// Metrics API — token/cost/latency observability
		metrics := api.Group("/metrics")
		{
			metrics.GET("/summary", r.getMetricsSummary)
			metrics.GET("", r.listMetrics)
			metrics.GET("/:id", r.getMetricsByID)
		}
	}

	// WebSocket endpoint
	r.engine.GET("/ws/pipeline", r.pipelineWebSocket)
}

// healthCheck handles health check requests.
func (r *Router) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":     "ok",
		"ws_clients": r.hub.ClientCount(),
	})
}

// startPipeline handles pipeline start requests.
func (r *Router) startPipeline(c *gin.Context) {
	var req struct {
		Input       string `json:"input" binding:"required"`
		WorkspaceID string `json:"workspace_id"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		log.Printf("[Pipeline] Invalid request: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	log.Printf("[Pipeline] Starting: workspace=%s input=%q", req.WorkspaceID, req.Input)

	state, err := r.orchestrator.Start(c.Request.Context(), req.Input, req.WorkspaceID)
	if err != nil {
		log.Printf("[Pipeline] Failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	log.Printf("[Pipeline] Started: id=%s", state.ID)
	c.JSON(http.StatusOK, gin.H{
		"id":             state.ID,
		"status":         string(state.Status),
		"current_stage":  state.CurrentStage,
		"input":          state.Input,
		"stage_outputs":  state.StageOutputs,
		"human_inputs":   state.HumanInputs,
		"active_stages":  state.ActiveStages,
		"fix_loop_count": state.FixLoopCount,
		"workspace_id":   state.WorkspaceID,
		"created_at":     state.CreatedAt,
		"updated_at":     state.UpdatedAt,
	})
}

// getPipelineStatus handles pipeline status requests.
func (r *Router) getPipelineStatus(c *gin.Context) {
	id := c.Param("id")

	state, err := r.orchestrator.GetStatus(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pipeline not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"id":             state.ID,
		"status":         string(state.Status),
		"current_stage":  state.CurrentStage,
		"input":          state.Input,
		"stage_outputs":  state.StageOutputs,
		"human_inputs":   state.HumanInputs,
		"workspace_id":   state.WorkspaceID,
		"active_stages":  state.ActiveStages,
		"fix_loop_count": state.FixLoopCount,
		"error":          state.Error,
		"created_at":     state.CreatedAt,
		"updated_at":     state.UpdatedAt,
	})
}

// injectInput handles human input injection.
func (r *Router) injectInput(c *gin.Context) {
	var req struct {
		PipelineID string `json:"pipeline_id" binding:"required"`
		Stage      string `json:"stage" binding:"required"`
		Input      string `json:"input" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := r.orchestrator.InjectInput(c.Request.Context(), req.PipelineID, req.Stage, req.Input); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// resumePipeline handles pipeline resume requests.
func (r *Router) resumePipeline(c *gin.Context) {
	id := c.Param("id")

	if err := r.orchestrator.Resume(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// replayPipeline clears downstream stages and resumes from a selected stage.
func (r *Router) replayPipeline(c *gin.Context) {
	var req struct {
		PipelineID string `json:"pipeline_id" binding:"required"`
		Stage      string `json:"stage" binding:"required"`
		Input      string `json:"input,omitempty"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	state, err := r.orchestrator.ReplayFromStage(c.Request.Context(), req.PipelineID, req.Stage, req.Input)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, state)
}

// listPipelines handles list pipelines requests.
func (r *Router) listPipelines(c *gin.Context) {
	var states []*pipeline.PipelineState
	var err error

	wsID := c.Query("workspace_id")
	if wsID != "" {
		states, err = r.orchestrator.ListByWorkspace(wsID)
	} else {
		states, err = r.orchestrator.List()
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	type pipelineSummary struct {
		ID           string    `json:"id"`
		Status       string    `json:"status"`
		CurrentStage string    `json:"current_stage"`
		Input        string    `json:"input"`
		ActiveStages []string  `json:"active_stages"`
		WorkspaceID  string    `json:"workspace_id"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}

	summaries := make([]pipelineSummary, 0, len(states))
	for _, s := range states {
		if s == nil {
			continue
		}
		summaries = append(summaries, pipelineSummary{
			ID:           s.ID,
			Status:       string(s.Status),
			CurrentStage: s.CurrentStage,
			Input:        s.Input,
			ActiveStages: s.ActiveStages,
			WorkspaceID:  s.WorkspaceID,
			CreatedAt:    s.CreatedAt,
			UpdatedAt:    s.UpdatedAt,
		})
	}

	c.JSON(http.StatusOK, summaries)
}

func (r *Router) listSkills(c *gin.Context) {
	c.JSON(http.StatusOK, r.orchestrator.ListSkills())
}

func (r *Router) getKnowledgeRecall(c *gin.Context) {
	hits, err := r.orchestrator.KnowledgeRecall(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, hits)
}

func (r *Router) getCrossStackFacts(c *gin.Context) {
	facts, err := r.orchestrator.CrossStackFacts(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, facts)
}

func (r *Router) getRunReport(c *gin.Context) {
	report, err := r.orchestrator.Report(c.Param("id"))
	if err != nil {
		// Return empty report instead of 404 — frontend expects 200.
		c.JSON(http.StatusOK, gin.H{
			"path":    "",
			"content": "",
			"size":    0,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"path":    report.Path,
		"content": report.Content,
		"size":    report.Size,
	})
}

// deletePipeline handles delete pipeline requests.
// 删除指定流水线，包括：取消运行中的任务、清理沙箱、删除持久化数据
func (r *Router) deletePipeline(c *gin.Context) {
	id := c.Param("id")
	log.Printf("[Router] ====== 收到删除流水线请求 ======")
	log.Printf("[Router] deletePipeline: id=%s", id)

	if id == "" {
		log.Printf("[Router] ERROR 流水线ID为空")
		c.JSON(http.StatusBadRequest, gin.H{"error": "pipeline id is required"})
		return
	}

	if err := r.orchestrator.Delete(id); err != nil {
		log.Printf("[Router] ERROR 删除流水线失败: id=%s, error=%v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	log.Printf("[Router] ✓ 流水线删除成功: id=%s", id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// abortPipeline cancels a running pipeline and marks it as aborted.
func (r *Router) abortPipeline(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pipeline id is required"})
		return
	}
	if err := r.orchestrator.Abort(id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "aborted"})
}

// listWorkspaceFiles returns the file tree for a pipeline's sandbox.
func (r *Router) listWorkspaceFiles(c *gin.Context) {
	id := c.Param("id")
	files, err := r.orchestrator.ListWorkspaceFiles(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, files)
}

// readWorkspaceFile returns the content of a file in a pipeline's sandbox.
func (r *Router) readWorkspaceFile(c *gin.Context) {
	id := c.Param("id")
	relPath := c.Param("path")
	// Remove leading slash from wildcard param
	if len(relPath) > 0 && relPath[0] == '/' {
		relPath = relPath[1:]
	}
	if relPath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path is required"})
		return
	}
	result, err := r.orchestrator.ReadWorkspaceFile(id, relPath)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

// openWorkspace opens the pipeline's sandbox directory in the system file manager.
func (r *Router) openWorkspace(c *gin.Context) {
	id := c.Param("id")
	path, err := r.orchestrator.GetWorkspacePath(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	// Use 'open' on macOS, 'xdg-open' on Linux
	if err := openInSystem(path); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "path": path})
}

func openInSystem(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", path).Start()
	case "windows":
		return exec.Command("explorer", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// createWorkspace creates a new workspace from a local directory.
func (r *Router) createWorkspace(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
		Path string `json:"path" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	name := req.Name
	if name == "" {
		name = filepath.Base(req.Path)
	}
	w := r.wsMgr.Create(name, req.Path)
	c.JSON(http.StatusOK, w)
}

// listWorkspaces returns all workspaces.
func (r *Router) listWorkspaces(c *gin.Context) {
	c.JSON(http.StatusOK, r.wsMgr.List())
}

// deleteWorkspace removes a workspace.
// 只删除工作空间记录，不删除磁盘上的实际文件夹
func (r *Router) deleteWorkspace(c *gin.Context) {
	id := c.Param("id")
	log.Printf("[Router] ====== 收到删除工作空间请求 ======")
	log.Printf("[Router] deleteWorkspace: id=%s", id)

	if id == "" {
		log.Printf("[Router] ERROR 工作空间ID为空")
		c.JSON(http.StatusBadRequest, gin.H{"error": "workspace id is required"})
		return
	}

	r.wsMgr.Delete(id)
	// Cascade: also remove the workspace's chat records (pipelines) and their
	// sandboxes. Otherwise they linger as orphans and resurface if a workspace
	// with the same id is ever recreated.
	if err := r.orchestrator.DeleteByWorkspace(id); err != nil {
		log.Printf("[Router] cascade delete pipelines for workspace %s failed: %v", id, err)
	}
	log.Printf("[Router] ✓ 工作空间删除成功: id=%s", id)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// browseDir opens a native OS folder picker and returns the selected path.
func (r *Router) browseDir(c *gin.Context) {
	path, err := nativeFolderPicker()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": path})
}

// nativeFolderPicker opens a native OS folder selection dialog.
func nativeFolderPicker() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		script := "POSIX path of (choose folder with prompt \"Select workspace directory\")"
		out, err := exec.Command("osascript", "-e", script).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	case "windows":
		script := `Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description = "Select workspace directory"; if ($d.ShowDialog() -eq "OK") { $d.SelectedPath } else { "" }`
		out, err := exec.Command("powershell", "-NoProfile", "-Command", script).Output()
		if err != nil {
			return "", err
		}
		path := strings.TrimSpace(string(out))
		if path == "" {
			return "", fmt.Errorf("no folder selected")
		}
		return path, nil
	default:
		return "", fmt.Errorf("folder picker not supported on %s", runtime.GOOS)
	}
}

// chatHandler handles simple LLM chat requests.
func (r *Router) chatHandler(c *gin.Context) {
	var req struct {
		Message string `json:"message" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	reply, err := r.orchestrator.Chat(ctx, req.Message)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"reply": reply,
	})
}

// resolvePermission handles user responses to permission requests from the AI agent.
// The frontend calls this after displaying a confirmation dialog.
func (r *Router) resolvePermission(c *gin.Context) {
	var req struct {
		RequestID string `json:"request_id" binding:"required"`
		Action    string `json:"action" binding:"required"` // "allow_once", "allow_always", "deny"
		Message   string `json:"message,omitempty"`         // user feedback when denying
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := r.orchestrator.ResolvePermission(&permission.Response{
		RequestID: req.RequestID,
		Action:    req.Action,
		Message:   req.Message,
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// streamPipeline handles SSE streaming for a specific pipeline.
// Subscribes to orchestrator events and forwards them as SSE data chunks.
func (r *Router) streamPipeline(c *gin.Context) {
	id := c.Param("id")
	log.Printf("[Router] SSE stream request: pipeline=%s", id)

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "streaming not supported"})
		return
	}

	// Subscribe to events for this pipeline
	ch := r.orchestrator.Subscribe(id)
	defer r.orchestrator.Unsubscribe(id, ch)

	// Send initial connection event
	if _, err := fmt.Fprintf(c.Writer, ": connected\n\n"); err != nil {
		log.Printf("[Router] SSE write error on connect: %v", err)
		return
	}
	flusher.Flush()

	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(event)
			if err != nil {
				log.Printf("[Router] SSE JSON marshal error: %v", err)
				continue
			}
			if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
				log.Printf("[Router] SSE write error: %v", err)
				return
			}
			flusher.Flush()
		}
	}
}

// pipelineWebSocket handles WebSocket upgrade and connection management.
func (r *Router) pipelineWebSocket(c *gin.Context) {
	conn, err := r.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("[WS] upgrade error: %v", err)
		return
	}

	r.hub.Register(conn)

	// Read loop: keep connection alive and detect disconnections.
	go func() {
		defer func() {
			r.hub.Unregister(conn)
		}()
		for {
			_, _, err := conn.ReadMessage()
			if err != nil {
				break
			}
		}
	}()
}

// Serve starts the HTTP server on the given address.
func (r *Router) Serve(addr string) error {
	log.Printf("[Server] listening on %s", addr)
	return r.engine.Run(addr)
}

// --- Metrics API handlers ---

// getMetricsByID returns metrics for a single pipeline.
func (r *Router) getMetricsByID(c *gin.Context) {
	id := c.Param("id")
	if r.metrics == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "metrics not available"})
		return
	}
	record, ok := r.metrics.Get(id)
	if !ok && r.orchestrator != nil {
		r.orchestrator.BackfillMetrics()
		record, ok = r.metrics.Get(id)
	}
	if !ok {
		// Return empty metrics instead of 404 — frontend expects 200.
		c.JSON(http.StatusOK, gin.H{
			"pipeline_id":       id,
			"total_tokens":      0,
			"total_cost":        0,
			"total_duration_ms": 0,
			"stages":            []interface{}{},
		})
		return
	}
	c.JSON(http.StatusOK, record)
}

// listMetrics returns metrics for all pipelines.
func (r *Router) listMetrics(c *gin.Context) {
	if r.metrics == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "metrics not available"})
		return
	}
	records := r.metrics.List()
	if len(records) == 0 && r.orchestrator != nil {
		r.orchestrator.BackfillMetrics()
		records = r.metrics.List()
	}
	c.JSON(http.StatusOK, records)
}

// getMetricsSummary returns aggregated metrics statistics.
func (r *Router) getMetricsSummary(c *gin.Context) {
	if r.metrics == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "metrics not available"})
		return
	}
	summary := r.metrics.Summary()
	if summary.TotalPipelines == 0 && r.orchestrator != nil {
		r.orchestrator.BackfillMetrics()
		summary = r.metrics.Summary()
	}
	c.JSON(http.StatusOK, summary)
}

// getPipelineDiffs returns structured diff data for files modified by a pipeline.
// It compares generated file content against the original files in the workspace.
func (r *Router) getPipelineDiffs(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pipeline id required"})
		return
	}

	state, err := r.orchestrator.GetStatus(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "pipeline not found"})
		return
	}

	// Extract generated files from generate stage output
	type fileDiff struct {
		Path      string `json:"path"`
		Status    string `json:"status"`
		Original  string `json:"original,omitempty"`
		Modified  string `json:"modified,omitempty"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
	}

	var diffs []fileDiff

	// Collect generated files from generate stage
	genOutput, hasGen := state.StageOutputs["generate"]
	if hasGen && genOutput != nil && genOutput.Data != nil {
		genFiles, _ := genOutput.Data["generated_files"]
		if m, ok := genFiles.(map[string]interface{}); ok {
			for path, content := range m {
				modified, _ := content.(string)
				fd := fileDiff{
					Path:     path,
					Modified: modified,
					Status:   "added",
				}

				// Read the pre-change baseline from git HEAD rather than the
				// working tree. The develop stage has already written the
				// modified content to the working tree, so reading the working
				// tree here would return that modified content and the file
				// would wrongly appear "unchanged". HEAD is the stable baseline;
				// a path not present at HEAD stays in its default "added" status.
				orig, existsAtHead, _ := r.orchestrator.ReadWorkspaceFileHEAD(id, path)
				if existsAtHead {
					if orig != modified {
						fd.Status = "modified"
						fd.Original = orig
						fd.Additions, fd.Deletions = countLineDiffs(orig, modified)
					} else {
						fd.Status = "unchanged"
						fd.Original = orig
					}
				}

				diffs = append(diffs, fd)
			}
		}
	}

	// Also check develop stage for additional modified files
	devOutput, hasDev := state.StageOutputs["develop"]
	if hasDev && devOutput != nil {
		for _, path := range devOutput.FilesModified {
			// Skip if already included from generate stage
			found := false
			for _, d := range diffs {
				if d.Path == path {
					found = true
					break
				}
			}
			if !found {
				// Read the current version from workspace
				if result, err := r.orchestrator.ReadWorkspaceFile(id, path); err == nil {
					diffs = append(diffs, fileDiff{
						Path:     path,
						Status:   "modified",
						Modified: result.Content,
					})
				}
			}
		}
	}

	if diffs == nil {
		diffs = []fileDiff{}
	}

	c.JSON(http.StatusOK, gin.H{"files": diffs})
}

// countLineDiffs counts added and deleted lines between two strings.
func countLineDiffs(original, modified string) (additions, deletions int) {
	oldLines := strings.Split(original, "\n")
	newLines := strings.Split(modified, "\n")

	oldSet := make(map[string]int)
	for _, l := range oldLines {
		oldSet[l]++
	}

	newSet := make(map[string]int)
	for _, l := range newLines {
		newSet[l]++
	}

	for l, cnt := range newSet {
		if oldCnt, ok := oldSet[l]; ok {
			if cnt > oldCnt {
				additions += cnt - oldCnt
			}
		} else {
			additions += cnt
		}
	}

	for l, cnt := range oldSet {
		if newCnt, ok := newSet[l]; ok {
			if cnt > newCnt {
				deletions += cnt - newCnt
			}
		} else {
			deletions += cnt
		}
	}

	return
}

// corsMiddleware sets CORS headers for development.
func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}
