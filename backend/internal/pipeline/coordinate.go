package pipeline

import (
	"context"
	"fmt"
	"log"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

func init() {
	RegisterStage("coordinate", func(deps StageDeps) Stage {
		return NewCoordinateStage(deps.LLM, deps.WS, deps.Cfg)
	})
}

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

func (s *CoordinateStage) Name() string                          { return "coordinate" }
func (s *CoordinateStage) Type() StageType                       { return StageTypeCoordinate }
func (s *CoordinateStage) HumanIntervention() *InterventionPoint { return nil }

// Process performs workspace coordination.
func (s *CoordinateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Coordinate] ====== 工作空间协调阶段开始 ======")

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
			fileTree = TruncateString(ft, s.cfg.Context.FileTreeMax)
			log.Printf("[Coordinate] 文件树获取成功: %d 字符", len(fileTree))
		}
	}

	// Read project source files for downstream LLM context (20KB budget)
	projectContext := ""
	if ws != nil {
		projectContext = ReadProjectContext(ws, int64(s.cfg.Context.ProjectBudget))
		log.Printf("[Coordinate] 项目上下文读取完成: %d 字符", len(projectContext))
	}

	// If there's workspace context from other running pipelines, include it
	coordinationNote := ""
	if input.WorkspaceContext != "" {
		coordinationNote = fmt.Sprintf("\n## 工作空间协调\n%s\n", input.WorkspaceContext)
		log.Printf("[Coordinate] 检测到其他并行任务，已加入协调上下文")
	}

	summary := fmt.Sprintf("工作空间协调完成。输入: %s%s", input.UserInput, coordinationNote)
	data := map[string]interface{}{
		"file_tree":         fileTree,
		"workspace_context": input.WorkspaceContext,
		"project_context":   projectContext,
	}

	log.Printf("[Coordinate] ====== 工作空间协调阶段完成 ======")

	return &StageOutput{
		Result:     summary,
		Data:       data,
		Confidence: 1.0,
	}, nil
}
