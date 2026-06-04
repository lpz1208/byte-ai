package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

type GrepParams struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Include string `json:"include"`
}

type GrepTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

func NewGrepTool(ws *workspace.Workspace, permHandler *permission.Handler) *GrepTool {
	return &GrepTool{workspace: ws, permHandler: permHandler}
}

func (t *GrepTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "grep_search",
		Desc: "Search for a regex pattern across files in the project (like grep).\n" +
			"- pattern: Go-compatible regular expression (e.g. \"func.*Handler\", \"import \\(\".\n" +
			"- include: optional file glob filter (e.g. \"*.go\", \"*.vue\") to narrow results.\n" +
			"- Automatically skips node_modules, .git, and dist directories.\n" +
			"- Results show file:line_number: matching_line format, max 100 matches.\n" +
			"- Use this to find where a function/class/variable is defined or used.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"pattern": {
				Type: "string",
				Desc: "The regex pattern to search for",
			},
			"path": {
				Type: "string",
				Desc: "The directory to search in (defaults to workspace root)",
			},
			"include": {
				Type: "string",
				Desc: "File glob pattern to include, e.g. *.go",
			},
		}),
	}, nil
}

func (t *GrepTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params GrepParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse grep params: %w", err)
	}

	searchPath := params.Path
	if searchPath == "" && t.workspace != nil {
		searchPath = t.workspace.Root()
	}
	if !filepath.IsAbs(searchPath) && t.workspace != nil {
		searchPath = filepath.Join(t.workspace.Root(), searchPath)
	}

	// ── Permission checks ──
	if t.workspace != nil {
		if err := t.checkReadPermission(ctx, searchPath); err != nil {
			return "", err
		}
	}

	re, err := regexp.Compile(params.Pattern)
	if err != nil {
		return "", fmt.Errorf("invalid regex pattern: %w", err)
	}

	var matches []string
	maxMatches := 100

	err = filepath.Walk(searchPath, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == "node_modules" || info.Name() == ".git" || info.Name() == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if params.Include != "" {
			matched, _ := filepath.Match(params.Include, info.Name())
			if !matched {
				return nil
			}
		}

		contentBytes, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(contentBytes), "\n")
		for lineNum, line := range lines {
			if re.MatchString(line) {
				relPath, _ := filepath.Rel(searchPath, path)
				matches = append(matches, fmt.Sprintf("%s:%d: %s", relPath, lineNum+1, line))
				if len(matches) >= maxMatches {
					return fmt.Errorf("reached max matches")
				}
			}
		}
		return nil
	})
	_ = err

	if len(matches) == 0 {
		return "No matches found", nil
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
func (t *GrepTool) checkReadPermission(ctx context.Context, searchPath string) error {
	// Gate 1: Protected directory check
	if workspace.IsProtectedPath(searchPath) {
		return fmt.Errorf("permission denied: %q is in a protected system directory", searchPath)
	}

	// Gate 2: External path detection
	if workspace.IsExternalPath(t.workspace, searchPath) {
		if err := t.requestPermission(ctx, "external_directory", searchPath,
			fmt.Sprintf("Search content in external directory %s", searchPath)); err != nil {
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
				fmt.Sprintf("Search content in %s", searchPath)); err != nil {
				return err
			}
			checker.MarkAllowed("read", searchPath)
		default:
		}
	}

	return nil
}

// requestPermission sends a permission request and blocks until resolved.
func (t *GrepTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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
