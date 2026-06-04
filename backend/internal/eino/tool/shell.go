package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

type ShellParams struct {
	Command    string `json:"command"`
	WorkingDir string `json:"workingDir"`
	Timeout    int    `json:"timeout"`
}

type ShellTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

func NewShellTool(ws *workspace.Workspace, permHandler *permission.Handler) *ShellTool {
	return &ShellTool{workspace: ws, permHandler: permHandler}
}

func (t *ShellTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "shell_exec",
		Desc: "Execute a shell command in the project workspace directory.\n" +
			"- Use this to run builds (npm run build, go build), tests (npm test, go test), installs (npm install, go mod tidy), or any other CLI command.\n" +
			"- Commands run with the workspace root as the working directory (override with workingDir parameter).\n" +
			"- Default timeout is 120 seconds; set the timeout parameter (in milliseconds) for longer-running commands.\n" +
			"- Output exceeding 2000 lines or 50KB is truncated. Full content is saved to .byte-ai/truncation/ for later retrieval.",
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

	// ── Permission checks ──
	if t.workspace != nil {
		if err := t.checkShellPermission(ctx, workingDir, params.Command); err != nil {
			return "", err
		}
	}

	timeoutMs := params.Timeout
	if timeoutMs <= 0 {
		timeoutMs = 120000
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	ctxWithTimeout, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Cross-platform shell selection
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctxWithTimeout, "cmd", "/c", params.Command)
	} else {
		cmd = exec.CommandContext(ctxWithTimeout, "sh", "-c", params.Command)
	}
	cmd.Dir = workingDir

	output, err := cmd.CombinedOutput()
	result := string(output)

	// Apply unified truncation (saves overflow to .byte-ai/truncation/).
	wsRoot := ""
	if t.workspace != nil {
		wsRoot = t.workspace.Root()
	}
	result = toolutil.TruncateOutput(result, wsRoot)

	if err != nil {
		// Distinguish infrastructure errors from command failures.
		// Infrastructure errors (timeout, context cancel, command not found)
		// should return a Go error to halt the agent loop.
		// Command failures (non-zero exit code) should return the output as
		// a string so the LLM can see the error and self-correct.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// Command ran but exited with non-zero code — return output to LLM.
			exitCode := exitErr.ExitCode()
			logMsg := fmt.Sprintf("command exited with code %d", exitCode)
			if result == "" {
				return fmt.Sprintf("%s (no output)", logMsg), nil
			}
			return fmt.Sprintf("%s:\n%s", logMsg, result), nil
		}
		// Infrastructure error: timeout, cancel, command not found, etc.
		if ctxWithTimeout.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("command timed out after %v: %s", timeout, result)
		}
		return "", fmt.Errorf("command failed: %w\n%s", err, result)
	}

	return result, nil
}

// checkShellPermission runs permission gates before executing a shell command.
func (t *ShellTool) checkShellPermission(ctx context.Context, workingDir, command string) error {
	// Gate 1: Protected directory check for working dir
	if workspace.IsProtectedPath(workingDir) {
		return fmt.Errorf("permission denied: working directory %q is in a protected system directory", workingDir)
	}

	// Gate 2: External working directory
	if t.workspace != nil && workspace.IsExternalPath(t.workspace, workingDir) {
		if err := t.requestPermission(ctx, "external_directory", workingDir,
			fmt.Sprintf("Run shell command in external directory: %s", workingDir)); err != nil {
			return err
		}
	}

	// Gate 3: Shell permission (rule-based)
	if t.permHandler != nil {
		checker := t.workspace.PermissionChecker()
		rule := checker.Evaluate("shell", workingDir)
		switch rule.Action {
		case workspace.ActionDeny:
			return fmt.Errorf("permission denied: shell rule blocks commands in %q", workingDir)
		case workspace.ActionAsk:
			if err := t.requestPermission(ctx, "shell", workingDir,
				fmt.Sprintf("Execute shell command: %s", truncateCommand(command, 100))); err != nil {
				return err
			}
			checker.MarkAllowed("shell", workingDir)
		default:
			// ActionAllow — proceed
		}
	}

	return nil
}

// requestPermission sends a permission request and blocks until resolved.
func (t *ShellTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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

// truncateCommand truncates a command string for display.
func truncateCommand(cmd string, maxLen int) string {
	if len(cmd) <= maxLen {
		return cmd
	}
	return cmd[:maxLen-3] + "..."
}
