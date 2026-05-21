package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/super-individual/backend/internal/orchestrator"
)

// Router represents the HTTP router with orchestrator and WebSocket support.
type Router struct {
	engine       *gin.Engine
	orchestrator *orchestrator.Orchestrator
	hub          *Hub
	upgrader     websocket.Upgrader
}

// NewRouter creates a new router wired to the given orchestrator and WebSocket hub.
func NewRouter(orch *orchestrator.Orchestrator, hub *Hub) *Router {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery())
	engine.Use(loggerMiddleware())
	engine.Use(corsMiddleware())

	r := &Router{
		engine:       engine,
		orchestrator: orch,
		hub:          hub,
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
			pipeline.GET("/list", r.listPipelines)
			pipeline.DELETE("/:id", r.deletePipeline)
		}

		// Chat API
		api.POST("/chat", r.chatHandler)
	}

	// WebSocket endpoint
	r.engine.GET("/ws/pipeline", r.pipelineWebSocket)
}

// healthCheck handles health check requests.
func (r *Router) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"ws_clients": r.hub.ClientCount(),
	})
}

// startPipeline handles pipeline start requests.
func (r *Router) startPipeline(c *gin.Context) {
	var req struct {
		Input string `json:"input" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	state, err := r.orchestrator.Start(c.Request.Context(), req.Input)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"id":             state.ID,
		"status":         string(state.Status),
		"current_stage":  state.CurrentStage,
		"input":          state.Input,
		"stage_outputs":  state.StageOutputs,
		"human_inputs":   state.HumanInputs,
		"active_stages":  state.ActiveStages,
		"fix_loop_count": state.FixLoopCount,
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
		"id":            state.ID,
		"status":        string(state.Status),
		"current_stage": state.CurrentStage,
		"input":         state.Input,
		"stage_outputs":  state.StageOutputs,
		"human_inputs":  state.HumanInputs,
		"active_stages": state.ActiveStages,
		"fix_loop_count": state.FixLoopCount,
		"error":         state.Error,
		"created_at":    state.CreatedAt,
		"updated_at":    state.UpdatedAt,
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

// listPipelines handles list pipelines requests.
func (r *Router) listPipelines(c *gin.Context) {
	states, err := r.orchestrator.List()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	type pipelineSummary struct {
		ID            string    `json:"id"`
		Status        string    `json:"status"`
		CurrentStage  string    `json:"current_stage"`
		Input         string    `json:"input"`
		ActiveStages  []string  `json:"active_stages"`
		CreatedAt     time.Time `json:"created_at"`
		UpdatedAt     time.Time `json:"updated_at"`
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
			CreatedAt:    s.CreatedAt,
			UpdatedAt:    s.UpdatedAt,
		})
	}

	c.JSON(http.StatusOK, summaries)
}

// deletePipeline handles delete pipeline requests.
func (r *Router) deletePipeline(c *gin.Context) {
	id := c.Param("id")

	if err := r.orchestrator.Delete(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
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

// loggerMiddleware is a minimal request logger.
func loggerMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Printf("[HTTP] %s %s %d %v", c.Request.Method, c.Request.URL.Path, c.Writer.Status(), time.Since(start))
	}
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
