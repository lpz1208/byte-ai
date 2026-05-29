package tool

import (
	"github.com/cloudwego/eino/components/tool"
	"github.com/super-individual/backend/internal/workspace"
)

func NewToolSet(ws *workspace.Workspace) []tool.BaseTool {
	return []tool.BaseTool{
		NewFileEditTool(ws),
		NewFileWriteTool(ws),
		NewFileReadTool(ws),
		NewShellTool(ws),
		NewGrepTool(ws),
		NewGlobTool(ws),
	}
}
