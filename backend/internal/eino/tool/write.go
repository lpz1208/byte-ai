package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/format"
	"github.com/super-individual/backend/internal/lsp"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/workspace"
)

// WriteParams defines the parameters for the file_write tool.
type WriteParams struct {
	FilePath string `json:"filePath"`
	Content  string `json:"content"`
}

// FileWriteTool writes complete file contents, auto-creating directories.
type FileWriteTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
	tracker     *FileTracker
}

// NewFileWriteTool creates a FileWriteTool.
func NewFileWriteTool(ws *workspace.Workspace, permHandler *permission.Handler, tracker *FileTracker) *FileWriteTool {
	return &FileWriteTool{workspace: ws, permHandler: permHandler, tracker: tracker}
}

// Info returns the tool's metadata.
func (t *FileWriteTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_write",
		Desc: "Writes a complete file to the workspace (creates or overwrites). Creates parent directories automatically.\n" +
			"- Use this to create NEW files.\n" +
			"- For SMALL changes to existing files, prefer file_edit instead.\n" +
			"- The content parameter must contain the COMPLETE file content (this overwrites the entire file).",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"filePath": {
				Type: "string",
				Desc: "The absolute path to the file to write",
			},
			"content": {
				Type: "string",
				Desc: "The complete file content to write",
			},
		}),
	}, nil
}

// InvokableRun executes the write operation.
func (t *FileWriteTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params WriteParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse write params: %w", err)
	}

	relPath := params.FilePath

	if t.workspace == nil {
		// Fallback: direct file access
		if err := os.MkdirAll(filepath.Dir(relPath), 0755); err != nil {
			return "", fmt.Errorf("failed to create directory: %w", err)
		}
		if err := os.WriteFile(relPath, []byte(params.Content), 0644); err != nil {
			return "", fmt.Errorf("failed to write file: %w", err)
		}
		return fmt.Sprintf("Successfully wrote %d bytes to %s", len(params.Content), relPath), nil
	}

	// ── Permission checks ──
	if err := t.checkPermission(ctx, relPath, params.Content); err != nil {
		return "", err
	}

	// Acquire file-level lock to prevent concurrent writes
	unlock := LockFile(relPath)
	defer unlock()

	// Safe path via workspace
	if err := t.workspace.WriteFile(relPath, []byte(params.Content)); err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}

	// Record the file in the tracker for Agent mode file tracking
	t.tracker.Record(relPath)

	output := fmt.Sprintf("Successfully wrote %d bytes to %s", len(params.Content), relPath)

	// Auto-format the file (gofmt/prettier/ruff/etc.)
	absPath := filepath.Join(t.workspace.Root(), relPath)
	format.File(absPath)

	// LSP diagnostics: check for syntax/type errors after writing
	diags, _ := lsp.CheckAfterWrite(absPath)
	if len(diags) > 0 {
		output += "\n\nLSP errors detected in this file, please fix:\n" + lsp.FormatDiagnostics(diags)
	}

	return output, nil
}

// checkPermission runs all permission gates before writing.
func (t *FileWriteTool) checkPermission(ctx context.Context, relPath, content string) error {
	// Resolve to absolute path for checks
	absPath := relPath
	if !filepath.IsAbs(relPath) {
		absPath = filepath.Join(t.workspace.Root(), relPath)
	}

	// Gate 1: Protected directory check
	if workspace.IsProtectedPath(absPath) {
		return fmt.Errorf("permission denied: %q is in a protected system directory", relPath)
	}

	// Gate 2: External path detection
	if workspace.IsExternalPath(t.workspace, relPath) {
		if err := t.requestPermission(ctx, "external_directory", relPath,
			fmt.Sprintf("Write %d bytes to external path %s", len(content), relPath)); err != nil {
			return err
		}
	}

	// Gate 3: Edit permission (rule-based)
	if t.permHandler != nil {
		checker := t.workspace.PermissionChecker()
		rule := checker.Evaluate("edit", relPath)
		switch rule.Action {
		case workspace.ActionDeny:
			return fmt.Errorf("permission denied: edit rule blocks %q", relPath)
		case workspace.ActionAsk:
			if err := t.requestPermission(ctx, "edit", relPath,
				fmt.Sprintf("Write %d bytes to %s", len(content), relPath)); err != nil {
				return err
			}
			checker.MarkAllowed("edit", relPath)
		default:
			// ActionAllow — proceed
		}
	}

	return nil
}

// requestPermission sends a permission request and blocks until resolved.
func (t *FileWriteTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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
