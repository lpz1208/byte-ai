package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

// ReadParams defines the parameters for the file_read tool.
type ReadParams struct {
	FilePath string `json:"filePath"`
	Offset   int    `json:"offset"`
	Limit    int    `json:"limit"`
}

// FileReadTool reads file contents with line numbers, supports offset/limit.
type FileReadTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

// NewFileReadTool creates a FileReadTool.
func NewFileReadTool(ws *workspace.Workspace, permHandler *permission.Handler) *FileReadTool {
	return &FileReadTool{workspace: ws, permHandler: permHandler}
}

// Info returns the tool's metadata.
func (t *FileReadTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_read",
		Desc: "Reads a file with line numbers from the workspace. Use this to understand existing code before making changes.\n" +
			"- Pass a relative file path (e.g. \"src/App.vue\", \"README.md\", \"package.json\").\n" +
			"- For large files, use offset (0-indexed start line) and limit (max lines to read, default 2000).\n" +
			"- To explore a directory's contents, pass the directory path.\n" +
			"- IMPORTANT: Always read a file before editing or referencing it.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"filePath": {
				Type: "string",
				Desc: "The absolute path to the file or directory to read",
			},
			"offset": {
				Type: "integer",
				Desc: "Line number to start reading from (0-indexed, default 0)",
			},
			"limit": {
				Type: "integer",
				Desc: "Maximum number of lines to read (default 2000)",
			},
		}),
	}, nil
}

// InvokableRun executes the read operation.
func (t *FileReadTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params ReadParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse read params: %w", err)
	}

	if params.Limit <= 0 {
		params.Limit = 2000
	}

	relPath := params.FilePath

	// When workspace is available, use SafePath-protected reads
	if t.workspace != nil {
		// ── Permission checks ──
		if err := t.checkPermission(ctx, relPath); err != nil {
			return "", err
		}

		// Normalize "." and "" to mean "root directory"
		if relPath == "." || relPath == "" || relPath == "./" {
			relPath = ""
		}

		// Check if it's a directory via ListFiles
		files, listErr := t.workspace.ListFiles()
		if listErr == nil {
			for _, f := range files {
				if f.Path == relPath && f.IsDir {
					return readDirectoryFromFileInfos(files, relPath)
				}
			}
			// For root ("") or unmatched paths, list top-level entries
			if relPath == "" {
				return readDirectoryFromFileInfos(files, "")
			}
		}

		result, err := t.workspace.ReadFile(relPath)
		if err != nil {
			// Return error as string so the LLM can self-correct
			// (e.g. try a different path, or list directory contents first).
			return fmt.Sprintf("Could not read %q: %v. Try passing a specific file path, or use glob to find files.", relPath, err), nil
		}

		lines := strings.Split(result.Content, "\n")

		if params.Offset >= len(lines) {
			return "", fmt.Errorf("offset %d exceeds file length %d", params.Offset, len(lines))
		}

		end := params.Offset + params.Limit
		if end > len(lines) {
			end = len(lines)
		}

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("--- %s (lines %d-%d/%d) ---\n", relPath, params.Offset+1, end, len(lines)))
		for i := params.Offset; i < end; i++ {
			sb.WriteString(fmt.Sprintf("%d\t%s\n", i+1, lines[i]))
		}
		// Apply unified truncation for workspace reads.
		output := toolutil.TruncateOutput(sb.String(), t.workspace.Root())
		return output, nil
	}

	// Fallback: direct file access
	info, err := os.Stat(relPath)
	if err != nil {
		return fmt.Sprintf("Could not access %q: %v. Try a different path.", relPath, err), nil
	}

	if info.IsDir() {
		return readDirectory(relPath)
	}

	content, err := os.ReadFile(relPath)
	if err != nil {
		return fmt.Sprintf("Could not read file %q: %v.", relPath, err), nil
	}

	lines := strings.Split(string(content), "\n")

	if params.Offset >= len(lines) {
		return fmt.Sprintf("Offset %d exceeds file length %d for %s.", params.Offset, len(lines), relPath), nil
	}

	end := params.Offset + params.Limit
	if end > len(lines) {
		end = len(lines)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- %s (lines %d-%d/%d) ---\n", relPath, params.Offset+1, end, len(lines)))
	for i := params.Offset; i < end; i++ {
		sb.WriteString(fmt.Sprintf("%d\t%s\n", i+1, lines[i]))
	}

		// Apply unified truncation for direct file reads.
		output := toolutil.TruncateOutput(sb.String(), "")
		return output, nil
	}

// checkPermission runs all permission gates before reading.
func (t *FileReadTool) checkPermission(ctx context.Context, relPath string) error {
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
			fmt.Sprintf("Read external path %s", relPath)); err != nil {
			return err
		}
	}

	// Gate 3: Read permission (rule-based)
	if t.permHandler != nil {
		checker := t.workspace.PermissionChecker()
		rule := checker.Evaluate("read", relPath)
		switch rule.Action {
		case workspace.ActionDeny:
			return fmt.Errorf("permission denied: read rule blocks %q", relPath)
		case workspace.ActionAsk:
			if err := t.requestPermission(ctx, "read", relPath,
				fmt.Sprintf("Read file %s", relPath)); err != nil {
				return err
			}
			checker.MarkAllowed("read", relPath)
		default:
			// ActionAllow — proceed
		}
	}

	return nil
}

// requestPermission sends a permission request and blocks until resolved.
func (t *FileReadTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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

func readDirectoryFromFileInfos(files []workspace.FileInfo, dirPath string) (string, error) {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- Directory: %s ---\n", dirPath))
	for _, f := range files {
		parent := filepath.Dir(f.Path)
		if parent != dirPath && f.Path != dirPath {
			continue
		}
		if f.Path == dirPath {
			continue
		}
		name := filepath.Base(f.Path)
		if f.IsDir {
			sb.WriteString(fmt.Sprintf("  [dir]  %s/\n", name))
		} else {
			sb.WriteString(fmt.Sprintf("  [file] %s (%d bytes)\n", name, f.Size))
		}
	}
	return sb.String(), nil
}

func readDirectory(dirPath string) (string, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return "", fmt.Errorf("failed to read directory: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- Directory: %s ---\n", dirPath))
	for _, entry := range entries {
		if entry.IsDir() {
			sb.WriteString(fmt.Sprintf("  [dir]  %s/\n", entry.Name()))
		} else {
			info, _ := entry.Info()
			size := ""
			if info != nil {
				size = fmt.Sprintf(" (%d bytes)", info.Size())
			}
			sb.WriteString(fmt.Sprintf("  [file] %s%s\n", entry.Name(), size))
		}
	}

	return sb.String(), nil
}
