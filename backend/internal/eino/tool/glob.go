package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/workspace"
)

type GlobParams struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

type GlobTool struct {
	workspace *workspace.Workspace
}

func NewGlobTool(ws *workspace.Workspace) *GlobTool {
	return &GlobTool{workspace: ws}
}

func (t *GlobTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "glob_list",
		Desc: "List files matching a glob pattern (supports ** for recursive)",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"pattern": {
				Type: "string",
				Desc: "The glob pattern to match files, e.g. **/*.go",
			},
			"path": {
				Type: "string",
				Desc: "The base directory to search in (defaults to workspace root)",
			},
		}),
	}, nil
}

func (t *GlobTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params GlobParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse glob params: %w", err)
	}

	basePath := params.Path
	if basePath == "" && t.workspace != nil {
		basePath = t.workspace.Root()
	}
	if !filepath.IsAbs(basePath) && t.workspace != nil {
		basePath = filepath.Join(t.workspace.Root(), basePath)
	}

	fs := os.DirFS(basePath)
	matches, err := doublestar.Glob(fs, params.Pattern)
	if err != nil {
		return "", fmt.Errorf("glob error: %w", err)
	}

	maxResults := 200
	if len(matches) > maxResults {
		matches = matches[:maxResults]
	}

	if len(matches) == 0 {
		return "No files matched the pattern", nil
	}

	return strings.Join(matches, "\n"), nil
}
