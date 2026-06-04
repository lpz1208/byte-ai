package tool

import (
	"context"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/workspace"
)

// contextKey is used to pass pipeline metadata through context.Context
// without modifying all tool constructor signatures.
type contextKey string

// PipelineIDKey is the context key for the current pipeline ID.
// Tools read this from context to associate permission requests with a pipeline.
const PipelineIDKey contextKey = "pipeline_id"

// DoomLoopChecker is the interface that the pipeline package implements
// to detect repetitive tool calls. Defined here to avoid circular imports.
type DoomLoopChecker interface {
	Record(toolName, params string)
	IsDoomLoop() bool
	DoomLoopMessage() string
}

// ToolSetOption configures optional behaviour for the tool set.
type ToolSetOption func(*toolSetConfig)

type toolSetConfig struct {
	tracker  *FileTracker
	doomLoop DoomLoopChecker
}

// WithFileTracker returns a ToolSetOption that wires a FileTracker into
// the write and edit tools so they record every successfully written path.
func WithFileTracker(ft *FileTracker) ToolSetOption {
	return func(cfg *toolSetConfig) {
		cfg.tracker = ft
	}
}

// WithDoomLoopChecker returns a ToolSetOption that wraps each tool with
// doom loop detection. Before each invocation the checker records the
// call; if a loop is detected the tool returns a warning instead of
// executing the real operation.
func WithDoomLoopChecker(dlc DoomLoopChecker) ToolSetOption {
	return func(cfg *toolSetConfig) {
		cfg.doomLoop = dlc
	}
}

// NewToolSet creates the full set of file-operation tools for a workspace.
// If permHandler is nil, all operations proceed without permission checks (backward compatible).
// Optional behaviour can be configured via ToolSetOption (e.g. WithFileTracker).
func NewToolSet(ws *workspace.Workspace, permHandler *permission.Handler, opts ...ToolSetOption) []tool.BaseTool {
	var cfg toolSetConfig
	for _, o := range opts {
		o(&cfg)
	}

	baseTools := []tool.BaseTool{
		NewFileEditTool(ws, permHandler, cfg.tracker),
		NewFileWriteTool(ws, permHandler, cfg.tracker),
		NewFileReadTool(ws, permHandler),
		NewShellTool(ws, permHandler),
		NewGrepTool(ws, permHandler),
		NewGlobTool(ws, permHandler),
		NewRepoOverviewTool(ws, permHandler),
		NewLSPTool(ws, permHandler),
	}

	// Wrap tools with doom loop detection if a checker is provided.
	if cfg.doomLoop != nil {
		wrapped := make([]tool.BaseTool, len(baseTools))
		for i, t := range baseTools {
			if it, ok := t.(tool.InvokableTool); ok {
				wrapped[i] = &doomLoopWrapper{inner: it, checker: cfg.doomLoop}
			} else {
				wrapped[i] = t
			}
		}
		baseTools = wrapped
	}

	return baseTools
}

// doomLoopWrapper wraps a BaseTool with doom loop detection.
// It records every invocation and, if a loop is detected, returns a
// warning message to the LLM instead of executing the real tool.
type doomLoopWrapper struct {
	inner  tool.InvokableTool
	checker DoomLoopChecker
}

func (w *doomLoopWrapper) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	// Determine tool name for recording
	toolName := "unknown"
	if info, err := w.inner.Info(ctx); err == nil && info != nil {
		toolName = info.Name
	}

	w.checker.Record(toolName, argumentsInJSON)

	if w.checker.IsDoomLoop() {
		return w.checker.DoomLoopMessage(), nil
	}

	return w.inner.InvokableRun(ctx, argumentsInJSON, opts...)
}

func (w *doomLoopWrapper) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return w.inner.Info(ctx)
}
