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
	workspace *workspace.Workspace
}

// NewFileReadTool creates a FileReadTool.
func NewFileReadTool(ws *workspace.Workspace) *FileReadTool {
	return &FileReadTool{workspace: ws}
}

// Info returns the tool's metadata.
func (t *FileReadTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_read",
		Desc: "Reads a file with line numbers. Supports offset and limit for large files. Also reads directory listings.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"filePath": {
				Type: "string",
				Desc: "The absolute path to the file or directory to read",
			},
			"offset": {
				Type:    "integer",
				Desc:    "Line number to start reading from (0-indexed, default 0)",
			},
			"limit": {
				Type:    "integer",
				Desc:    "Maximum number of lines to read (default 2000)",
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

	filePath := params.FilePath
	if !filepath.IsAbs(filePath) && t.workspace != nil {
		filePath = filepath.Join(t.workspace.Root(), filePath)
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to stat path: %w", err)
	}

	if info.IsDir() {
		return readDirectory(filePath)
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	lines := strings.Split(string(content), "\n")

	if params.Offset >= len(lines) {
		return "", fmt.Errorf("offset %d exceeds file length %d", params.Offset, len(lines))
	}

	end := params.Offset + params.Limit
	if end > len(lines) {
		end = len(lines)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- %s (lines %d-%d/%d) ---\n", filePath, params.Offset, end-1, len(lines)))
	for i := params.Offset; i < end; i++ {
		sb.WriteString(fmt.Sprintf("%d\t%s\n", i, lines[i]))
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
