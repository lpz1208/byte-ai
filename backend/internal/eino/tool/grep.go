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
	"github.com/super-individual/backend/internal/workspace"
)

type GrepParams struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Include string `json:"include"`
}

type GrepTool struct {
	workspace *workspace.Workspace
}

func NewGrepTool(ws *workspace.Workspace) *GrepTool {
	return &GrepTool{workspace: ws}
}

func (t *GrepTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "grep_search",
		Desc: "Search files for lines matching a regex pattern",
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
	if len(result) > 5000 {
		result = result[:5000] + "\n... [truncated]"
	}
	return result, nil
}
