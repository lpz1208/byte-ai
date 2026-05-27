package pipeline

import (
	"context"
	"fmt"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

// CoordinateStage checks workspace context for conflicting tasks and
// produces a coordination summary before the pipeline proceeds to clarify.
type CoordinateStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewCoordinateStage constructs a CoordinateStage.
func NewCoordinateStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *CoordinateStage {
	return &CoordinateStage{llm: c, ws: ws, cfg: cfg}
}

func (s *CoordinateStage) Name() string                             { return "coordinate" }
func (s *CoordinateStage) Type() StageType                          { return StageTypeCoordinate }
func (s *CoordinateStage) HumanIntervention() *InterventionPoint    { return nil }

// Process performs workspace coordination.
func (s *CoordinateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Build workspace file tree for context
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	fileTree := ""
	if ws != nil {
		if ft, err := ws.FileTree(); err == nil {
			fileTree = TruncateString(ft, 4000)
		}
	}

	// If there's workspace context from other running pipelines, include it
	coordinationNote := ""
	if input.WorkspaceContext != "" {
		coordinationNote = fmt.Sprintf("\n## 工作空间协调\n%s\n", input.WorkspaceContext)
	}

	summary := fmt.Sprintf("工作空间协调完成。输入: %s%s", input.UserInput, coordinationNote)
	data := map[string]interface{}{
		"file_tree":         fileTree,
		"workspace_context": input.WorkspaceContext,
	}

	return &StageOutput{
		Result:     summary,
		Data:       data,
		Confidence: 1.0,
	}, nil
}
