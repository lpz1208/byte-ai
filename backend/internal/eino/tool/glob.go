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
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

type GlobParams struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

type GlobTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

func NewGlobTool(ws *workspace.Workspace, permHandler *permission.Handler) *GlobTool {
	return &GlobTool{workspace: ws, permHandler: permHandler}
}

func (t *GlobTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "glob_list",
		Desc: "List files matching a glob pattern in the project.\n" +
			"- Supports ** for recursive matching (e.g. \"**/*.go\", \"src/**/*.vue\", \"**/*test*\").\n" +
			"- Use this to discover what files exist before reading them.\n" +
			"- Returns up to 200 matching file paths, one per line.\n" +
			"- If no files match, returns 'No files matched the pattern'.",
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

	// ── Permission checks ──
	if t.workspace != nil {
		if err := t.checkReadPermission(ctx, basePath); err != nil {
			return "", err
		}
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

	result := strings.Join(matches, "\n")

	// Apply unified truncation.
	wsRoot := ""
	if t.workspace != nil {
		wsRoot = t.workspace.Root()
	}
	result = toolutil.TruncateOutput(result, wsRoot)

	return result, nil
}

// checkReadPermission runs permission gates before searching.
func (t *GlobTool) checkReadPermission(ctx context.Context, searchPath string) error {
	// Gate 1: Protected directory check
	if workspace.IsProtectedPath(searchPath) {
		return fmt.Errorf("permission denied: %q is in a protected system directory", searchPath)
	}

	// Gate 2: External path detection
	if workspace.IsExternalPath(t.workspace, searchPath) {
		if err := t.requestPermission(ctx, "external_directory", searchPath,
			fmt.Sprintf("Search files in external directory %s", searchPath)); err != nil {
			return err
		}
	}

	// Gate 3: Read permission (rule-based)
	if t.permHandler != nil {
		checker := t.workspace.PermissionChecker()
		rule := checker.Evaluate("read", searchPath)
		switch rule.Action {
		case workspace.ActionDeny:
			return fmt.Errorf("permission denied: read rule blocks %q", searchPath)
		case workspace.ActionAsk:
			if err := t.requestPermission(ctx, "read", searchPath,
				fmt.Sprintf("Search files in %s", searchPath)); err != nil {
				return err
			}
			checker.MarkAllowed("read", searchPath)
		default:
		}
	}

	return nil
}

// requestPermission sends a permission request and blocks until resolved.
func (t *GlobTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
	if t.permHandler == nil {
		return nil
	}
	pipelineID, _ := ctx.Value(PipelineIDKey).(string)
	_, err := t.permHandler.RequestPermission(ctx, &permission.Request{
		Permission: perm,
		FilePath:   filePath,
		Operation:  operation,
		PipelineID: pipelineID,
	})
	return err
}
