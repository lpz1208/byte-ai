package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/workspace"
)

type ShellParams struct {
	Command    string `json:"command"`
	WorkingDir string `json:"workingDir"`
	Timeout    int    `json:"timeout"`
}

type ShellTool struct {
	workspace *workspace.Workspace
}

func NewShellTool(ws *workspace.Workspace) *ShellTool {
	return &ShellTool{workspace: ws}
}

func (t *ShellTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "shell_exec",
		Desc: "Execute shell command in the workspace directory, with timeout control",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"command": {
				Type: "string",
				Desc: "The shell command to execute",
			},
			"workingDir": {
				Type: "string",
				Desc: "Working directory (defaults to workspace root)",
			},
			"timeout": {
				Type:    "integer",
				Desc:    "Timeout in milliseconds, default 120000",
			},
		}),
	}, nil
}

func (t *ShellTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params ShellParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse shell params: %w", err)
	}

	workingDir := params.WorkingDir
	if workingDir == "" && t.workspace != nil {
		workingDir = t.workspace.Root()
	}
	if !filepath.IsAbs(workingDir) && t.workspace != nil {
		workingDir = filepath.Join(t.workspace.Root(), workingDir)
	}

	timeoutMs := params.Timeout
	if timeoutMs <= 0 {
		timeoutMs = 120000
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	ctxWithTimeout, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctxWithTimeout, "cmd", "/c", params.Command)
	cmd.Dir = workingDir

	output, err := cmd.CombinedOutput()
	result := string(output)

	if len(result) > 4000 {
		result = "... [truncated, last 4000 bytes] ...\n" + result[len(result)-4000:]
	}

	if err != nil {
		if strings.Contains(err.Error(), "killed") {
			return "", fmt.Errorf("command timed out after %v: %s", timeout, result)
		}
		return "", fmt.Errorf("command failed: %w\n%s", err, result)
	}

	return result, nil
}
