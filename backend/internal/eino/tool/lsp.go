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
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

// LSPParams defines the parameters for the lsp tool.
type LSPParams struct {
	Operation string `json:"operation"` // definition, references, hover, symbol, implementation
	FilePath  string `json:"filePath"`
	Line      int    `json:"line"`   // 1-indexed
	Column    int    `json:"column"` // 1-indexed
	Query     string `json:"query"`  // for symbol search
}

// LSPTool provides Language Server Protocol navigation for Go code.
type LSPTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

// NewLSPTool creates a new LSPTool.
func NewLSPTool(ws *workspace.Workspace, permHandler *permission.Handler) *LSPTool {
	return &LSPTool{workspace: ws, permHandler: permHandler}
}

// Info returns the tool's metadata.
func (t *LSPTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "lsp",
		Desc: "Navigate Go code with language intelligence via gopls.\n" +
			"- definition: Jump to where a symbol is defined.\n" +
			"- references: Find all usages of a symbol across the workspace.\n" +
			"- hover: Get type/signature/documentation for a symbol.\n" +
			"- symbol: Search for symbols by name across the workspace (query required).\n" +
			"- implementation: Find concrete implementations of an interface.\n" +
			"- Requires gopls (install: go install golang.org/x/tools/gopls@latest).\n" +
			"- Provide filePath, line (1-based), and column (1-based) for position-based operations.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"operation": {
				Type: "string",
				Desc: "One of: definition, references, hover, symbol, implementation",
			},
			"filePath": {
				Type: "string",
				Desc: "The file path (relative to workspace root or absolute)",
			},
			"line": {
				Type: "integer",
				Desc: "Line number (1-based, as shown in editors)",
			},
			"column": {
				Type: "integer",
				Desc: "Column offset (1-based, as shown in editors)",
			},
			"query": {
				Type: "string",
				Desc: "Search query for symbol operation",
			},
		}),
	}, nil
}

// InvokableRun executes the LSP operation.
func (t *LSPTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params LSPParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse lsp params: %w", err)
	}

	// Check gopls availability.
	if _, err := exec.LookPath("gopls"); err != nil {
		return "gopls is not installed. Install it with: go install golang.org/x/tools/gopls@latest", nil
	}

	// Resolve workspace root for gopls.
	wsRoot := ""
	if t.workspace != nil {
		wsRoot = t.workspace.Root()
	}

	// ── Permission checks ──
	if params.FilePath != "" && t.workspace != nil {
		absPath := params.FilePath
		if !filepath.IsAbs(absPath) {
			absPath = filepath.Join(wsRoot, absPath)
		}
		if workspace.IsProtectedPath(absPath) {
			return "", fmt.Errorf("permission denied: %q is in a protected system directory", params.FilePath)
		}
	}

	// Dispatch operation.
	switch params.Operation {
	case "definition":
		return t.definition(ctx, params, wsRoot)
	case "references":
		return t.references(ctx, params, wsRoot)
	case "hover":
		return t.hover(ctx, params, wsRoot)
	case "symbol":
		return t.symbol(ctx, params, wsRoot)
	case "implementation":
		return t.implementation(ctx, params, wsRoot)
	default:
		return "", fmt.Errorf("unknown operation %q: must be one of definition, references, hover, symbol, implementation", params.Operation)
	}
}

// definition finds where a symbol is defined.
func (t *LSPTool) definition(ctx context.Context, params LSPParams, wsRoot string) (string, error) {
	filePath, err := t.resolveFilePath(params.FilePath, wsRoot)
	if err != nil {
		return "", err
	}
	pos := formatPosition(params.Line, params.Column)
	output, err := t.runGopls(ctx, wsRoot, "definition", fmt.Sprintf("%s:%s", filePath, pos))
	if err != nil {
		return "", err
	}
	if output == "" {
		return "No definition found", nil
	}
	return fmt.Sprintf("Definition:\n%s", formatGoplsLocations(output, wsRoot)), nil
}

// references finds all references to a symbol.
func (t *LSPTool) references(ctx context.Context, params LSPParams, wsRoot string) (string, error) {
	filePath, err := t.resolveFilePath(params.FilePath, wsRoot)
	if err != nil {
		return "", err
	}
	pos := formatPosition(params.Line, params.Column)
	output, err := t.runGopls(ctx, wsRoot, "references", fmt.Sprintf("%s:%s", filePath, pos))
	if err != nil {
		return "", err
	}
	if output == "" {
		return "No references found", nil
	}
	locations := formatGoplsLocations(output, wsRoot)
	lines := strings.Split(locations, "\n")
	return fmt.Sprintf("Found %d references:\n%s", len(lines), locations), nil
}

// hover returns type/signature information for a symbol.
func (t *LSPTool) hover(ctx context.Context, params LSPParams, wsRoot string) (string, error) {
	filePath, err := t.resolveFilePath(params.FilePath, wsRoot)
	if err != nil {
		return "", err
	}
	pos := formatPosition(params.Line, params.Column)
	output, err := t.runGopls(ctx, wsRoot, "hover", fmt.Sprintf("%s:%s", filePath, pos))
	if err != nil {
		return "", err
	}
	if output == "" {
		return "No hover information available", nil
	}
	return fmt.Sprintf("Hover info:\n%s", output), nil
}

// symbol searches for symbols by name across the workspace.
func (t *LSPTool) symbol(ctx context.Context, params LSPParams, wsRoot string) (string, error) {
	if params.Query == "" {
		return "", fmt.Errorf("query parameter is required for symbol search")
	}
	output, err := t.runGopls(ctx, wsRoot, "workspace.symbol", params.Query)
	if err != nil {
		return "", err
	}
	if output == "" {
		return fmt.Sprintf("No symbols matching %q found", params.Query), nil
	}
	return fmt.Sprintf("Symbols matching %q:\n%s", params.Query, formatSymbolResults(output, wsRoot)), nil
}

// implementation finds concrete implementations of an interface.
func (t *LSPTool) implementation(ctx context.Context, params LSPParams, wsRoot string) (string, error) {
	filePath, err := t.resolveFilePath(params.FilePath, wsRoot)
	if err != nil {
		return "", err
	}
	pos := formatPosition(params.Line, params.Column)
	output, err := t.runGopls(ctx, wsRoot, "implementation", fmt.Sprintf("%s:%s", filePath, pos))
	if err != nil {
		return "", err
	}
	if output == "" {
		return "No implementations found", nil
	}
	return fmt.Sprintf("Implementations:\n%s", formatGoplsLocations(output, wsRoot)), nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// resolveFilePath resolves a relative path against the workspace root.
func (t *LSPTool) resolveFilePath(relPath, wsRoot string) (string, error) {
	if relPath == "" {
		return "", fmt.Errorf("filePath is required for this operation")
	}
	if filepath.IsAbs(relPath) {
		return relPath, nil
	}
	if wsRoot == "" {
		return relPath, nil
	}
	return filepath.Join(wsRoot, relPath), nil
}

// formatPosition converts 1-based line and column to the "line:col" format gopls expects.
func formatPosition(line, col int) string {
	if line <= 0 {
		line = 1
	}
	if col <= 0 {
		col = 1
	}
	return fmt.Sprintf("%d:%d", line, col)
}

// runGopls executes a gopls CLI command with a timeout.
func (t *LSPTool) runGopls(ctx context.Context, wsRoot, command, arg string) (string, error) {
	timeout := 15 * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{command}
	if arg != "" {
		args = append(args, arg)
	}

	cmd := exec.CommandContext(ctx, "gopls", args...)
	if wsRoot != "" {
		cmd.Dir = wsRoot
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		// gopls returns errors as part of output for some commands.
		result := strings.TrimSpace(string(output))
		if result != "" {
			return result, nil
		}
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("gopls %s timed out after %v", command, timeout)
		}
		return "", fmt.Errorf("gopls %s failed: %w", command, err)
	}

	return strings.TrimSpace(string(output)), nil
}

// formatGoplsLocations formats gopls location output (file:line:col format) into
// human-readable references with relative paths.
func formatGoplsLocations(output, wsRoot string) string {
	lines := strings.Split(output, "\n")
	var formatted []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// gopls outputs: /abs/path/file.go:line:col-loc.line:col or just /abs/path/file.go:line:col
		// Make paths relative if wsRoot is set.
		if wsRoot != "" && strings.HasPrefix(line, wsRoot) {
			rel, err := filepath.Rel(wsRoot, line)
			if err == nil {
				// Keep the line:col suffix intact.
				// Find the first colon after the path.
				if idx := findColonAfterPath(rel); idx > 0 {
					formatted = append(formatted, rel)
				} else {
					formatted = append(formatted, rel)
				}
			} else {
				formatted = append(formatted, line)
			}
		} else {
			formatted = append(formatted, line)
		}
	}

	result := strings.Join(formatted, "\n")

	// Apply unified truncation.
	result = toolutil.TruncateOutput(result, wsRoot)
	return result
}

// formatSymbolResults formats workspace symbol search results.
func formatSymbolResults(output, wsRoot string) string {
	// gopls workspace.symbol outputs lines like:
	// /path/file.go:line:col-loc.line:col symbol_name [kind]
	// or just the raw output. We pass it through location formatting.
	return formatGoplsLocations(output, wsRoot)
}

// findColonAfterPath finds the first colon that separates a path from line numbers.
// Returns -1 if not found.
func findColonAfterPath(s string) int {
	// On Windows, paths can have colons (C:\), so skip drive letter colon.
	start := 0
	if len(s) >= 2 && s[1] == ':' {
		start = 2
	}
	for i := start; i < len(s); i++ {
		if s[i] == ':' {
			return i
		}
	}
	return -1
}

// requestPermission sends a permission request and blocks until resolved.
func (t *LSPTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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
