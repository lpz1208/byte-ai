package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/workspace"
)

// WriteParams defines the parameters for the file_write tool.
type WriteParams struct {
	FilePath string `json:"filePath"`
	Content  string `json:"content"`
}

// FileWriteTool writes complete file contents, auto-creating directories.
type FileWriteTool struct {
	workspace *workspace.Workspace
}

// NewFileWriteTool creates a FileWriteTool.
func NewFileWriteTool(ws *workspace.Workspace) *FileWriteTool {
	return &FileWriteTool{workspace: ws}
}

// Info returns the tool's metadata.
func (t *FileWriteTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_write",
		Desc: "Writes a complete file to the workspace, creating parent directories as needed",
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

	filePath := params.FilePath
	if !filepath.IsAbs(filePath) && t.workspace != nil {
		filePath = filepath.Join(t.workspace.Root(), filePath)
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	if err := os.WriteFile(filePath, []byte(params.Content), 0644); err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}

	return fmt.Sprintf("Successfully wrote %d bytes to %s", len(params.Content), filePath), nil
}
