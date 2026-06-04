package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/format"
	"github.com/super-individual/backend/internal/lsp"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/workspace"
)

type EditParams struct {
	FilePath   string `json:"filePath"`
	OldString  string `json:"oldString"`
	NewString  string `json:"newString"`
	ReplaceAll bool   `json:"replaceAll"`
}

type Replacer func(content, find string) iter.Seq[string]

func SimpleReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if strings.Contains(content, find) {
			yield(find)
		}
	}
}

func LineTrimmedReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")

		for i := 0; i <= len(lines)-len(findLines); i++ {
			match := true
			for j := range findLines {
				if strings.TrimSpace(lines[i+j]) != strings.TrimSpace(findLines[j]) {
					match = false
					break
				}
			}
			if match {
				fullMatch := strings.Join(lines[i:i+len(findLines)], "\n")
				if !yield(fullMatch) {
					return
				}
			}
		}
	}
}

func levenshtein(a, b string) int {
	la := utf8.RuneCountInString(a)
	lb := utf8.RuneCountInString(b)
	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
	}
	for i := 0; i <= la; i++ {
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}
	ra := []rune(a)
	rb := []rune(b)
	for j := 1; j <= lb; j++ {
		for i := 1; i <= la; i++ {
			if ra[i-1] == rb[j-1] {
				d[i][j] = d[i-1][j-1]
			} else {
				d[i][j] = min(d[i-1][j]+1, min(d[i][j-1]+1, d[i-1][j-1]+1))
			}
		}
	}
	return d[la][lb]
}

func BlockAnchorReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")
		if len(findLines) < 2 {
			return
		}
		firstLineTrimmed := strings.TrimSpace(findLines[0])
		lastLineTrimmed := strings.TrimSpace(findLines[len(findLines)-1])

		for i := 0; i <= len(lines)-len(findLines); i++ {
			if strings.TrimSpace(lines[i]) != firstLineTrimmed {
				continue
			}
			jEnd := i + len(findLines) - 1
			if jEnd >= len(lines) {
				continue
			}
			if strings.TrimSpace(lines[jEnd]) != lastLineTrimmed {
				continue
			}
			candidate := strings.Join(lines[i:jEnd+1], "\n")
			dist := levenshtein(strings.TrimSpace(candidate), strings.TrimSpace(find))
			maxDist := len([]rune(find)) / 3
			if dist <= maxDist {
				if !yield(candidate) {
					return
				}
			}
		}
	}
}

func WhitespaceNormalizedReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		normalize := func(s string) string {
			return strings.Join(strings.Fields(s), " ")
		}
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")
		for i := 0; i <= len(lines)-len(findLines); i++ {
			allMatch := true
			for j := range findLines {
				if normalize(lines[i+j]) != normalize(findLines[j]) {
					allMatch = false
					break
				}
			}
			if allMatch {
				fullMatch := strings.Join(lines[i:i+len(findLines)], "\n")
				if !yield(fullMatch) {
					return
				}
			}
		}
	}
}

func IndentationFlexibleReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		stripIndent := func(s string) string {
			return strings.TrimLeft(s, " \t")
		}
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")
		for i := 0; i <= len(lines)-len(findLines); i++ {
			allMatch := true
			for j := range findLines {
				if stripIndent(lines[i+j]) != stripIndent(findLines[j]) {
					allMatch = false
					break
				}
			}
			if allMatch {
				fullMatch := strings.Join(lines[i:i+len(findLines)], "\n")
				if !yield(fullMatch) {
					return
				}
			}
		}
	}
}

func EscapeNormalizedReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		normalizeEscape := func(s string) string {
			s = strings.ReplaceAll(s, "\\\"", "\"")
			s = strings.ReplaceAll(s, "\\n", "\n")
			s = strings.ReplaceAll(s, "\\t", "\t")
			s = strings.ReplaceAll(s, "\\\\", "\\")
			return s
		}
		if normalizeEscape(content) == normalizeEscape(find) {
			yield(content)
			return
		}
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")
		for i := 0; i <= len(lines)-len(findLines); i++ {
			allMatch := true
			for j := range findLines {
				if normalizeEscape(lines[i+j]) != normalizeEscape(findLines[j]) {
					allMatch = false
					break
				}
			}
			if allMatch {
				fullMatch := strings.Join(lines[i:i+len(findLines)], "\n")
				if !yield(fullMatch) {
					return
				}
			}
		}
	}
}

func TrimmedBoundaryReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		trimmedContent := strings.TrimSpace(content)
		trimmedFind := strings.TrimSpace(find)
		if strings.Contains(trimmedContent, trimmedFind) {
			startIdx := strings.Index(content, strings.TrimLeft(find, " \t\n\r"))
			if startIdx != -1 {
				endIdx := strings.Index(content[startIdx:], strings.TrimRight(find, " \t\n\r"))
				if endIdx != -1 {
					fullMatch := content[startIdx : startIdx+endIdx+len(strings.TrimRight(find, " \t\n\r"))]
					yield(fullMatch)
				}
			}
		}
	}
}

func ContextAwareReplacer(content, find string) iter.Seq[string] {
	return func(yield func(string) bool) {
		lines := strings.Split(content, "\n")
		findLines := strings.Split(find, "\n")
		if len(findLines) < 3 {
			return
		}
		for i := 0; i <= len(lines)-len(findLines); i++ {
			matchCount := 0
			for j := range findLines {
				if strings.TrimSpace(lines[i+j]) == strings.TrimSpace(findLines[j]) {
					matchCount++
				}
			}
			ratio := float64(matchCount) / float64(len(findLines))
			if ratio >= 0.5 {
				fullMatch := strings.Join(lines[i:i+len(findLines)], "\n")
				if !yield(fullMatch) {
					return
				}
			}
		}
	}
}

var replacers = []Replacer{
	SimpleReplacer,
	LineTrimmedReplacer,
	BlockAnchorReplacer,
	WhitespaceNormalizedReplacer,
	IndentationFlexibleReplacer,
	EscapeNormalizedReplacer,
	TrimmedBoundaryReplacer,
	ContextAwareReplacer,
}

func Replace(content, oldString, newString string, replaceAll bool) (string, error) {
	for _, replacer := range replacers {
		for match := range replacer(content, oldString) {
			idx := strings.Index(content, match)
			if idx == -1 {
				continue
			}
			if replaceAll {
				return strings.ReplaceAll(content, match, newString), nil
			}
			lastIdx := strings.LastIndex(content, match)
			if idx != lastIdx {
				continue
			}
			return content[:idx] + newString + content[idx+len(match):], nil
		}
	}
	return "", fmt.Errorf("could not find oldString in file after 8 layers of fuzzy matching")
}

type FileEditTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
	tracker     *FileTracker
}

func NewFileEditTool(ws *workspace.Workspace, permHandler *permission.Handler, tracker *FileTracker) *FileEditTool {
	return &FileEditTool{workspace: ws, permHandler: permHandler, tracker: tracker}
}

func (t *FileEditTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_edit",
		Desc: "Edits an existing file by replacing exact text. Prefer this over file_write for small changes.\n" +
			"- filePath: relative path to the file (e.g. \"src/App.vue\").\n" +
			"- oldString: the EXACT text to find (must match including whitespace and indentation).\n" +
			"- newString: the replacement text.\n" +
			"- The oldString must be unique in the file. Include more context if not unique.\n" +
			"- ALWAYS file_read the file first to see exact content before editing.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"filePath": {
				Type: "string",
				Desc: "The absolute path to the file to modify",
			},
			"oldString": {
				Type: "string",
				Desc: "The text to find and replace",
			},
			"newString": {
				Type: "string",
				Desc: "The replacement text",
			},
			"replaceAll": {
				Type:    "boolean",
				Desc:    "Replace all occurrences (default false)",
			},
		}),
	}, nil
}

func (t *FileEditTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params EditParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse edit params: %w", err)
	}

	relPath := params.FilePath

	// ── Permission checks (only when workspace is available) ──
	if t.workspace != nil {
		if err := t.checkEditPermission(ctx, relPath, params.OldString, params.NewString); err != nil {
			return "", err
		}
	}

	if t.workspace == nil {
		// Fallback: direct file access (no SafePath protection)
		contentBytes, err := os.ReadFile(relPath)
		if err != nil {
			return "", fmt.Errorf("failed to read file: %w", err)
		}
		newContent, err := Replace(string(contentBytes), params.OldString, params.NewString, params.ReplaceAll)
		if err != nil {
			// Return the error as a string so the LLM can self-correct
			// (e.g. re-read the file and try again with the exact content).
			return fmt.Sprintf("Edit failed for %s: %v. Please file_read the file first to see its exact content.", relPath, err), nil
		}
		if err := os.MkdirAll(filepath.Dir(relPath), 0755); err != nil {
			return "", fmt.Errorf("failed to create directory: %w", err)
		}
		if err := os.WriteFile(relPath, []byte(newContent), 0644); err != nil {
			return "", fmt.Errorf("failed to write file: %w", err)
		}
		return fmt.Sprintf("Successfully edited file %s", relPath), nil
	}

	// Safe path via workspace
	result, err := t.workspace.ReadFile(relPath)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	newContent, err := Replace(result.Content, params.OldString, params.NewString, params.ReplaceAll)
	if err != nil {
		// Return the error as a string so the LLM can self-correct
		// (e.g. re-read the file and try again with the exact content).
		return fmt.Sprintf("Edit failed for %s: %v. The oldString was not found in the file. Please file_read the file to see its exact content before editing.", relPath, err), nil
	}

	// Acquire file-level lock to prevent concurrent edits
	unlock := LockFile(relPath)
	defer unlock()

	if err := t.workspace.WriteFile(relPath, []byte(newContent)); err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}

	// Record the file in the tracker for Agent mode file tracking
	t.tracker.Record(relPath)

	output := fmt.Sprintf("Successfully edited file %s", relPath)

	// Auto-format the file (gofmt/prettier/ruff/etc.)
	absPath := filepath.Join(t.workspace.Root(), relPath)
	format.File(absPath)

	// LSP diagnostics: check for syntax/type errors after editing
	diags, _ := lsp.CheckAfterWrite(absPath)
	if len(diags) > 0 {
		output += "\n\nLSP errors detected in this file, please fix:\n" + lsp.FormatDiagnostics(diags)
	}

	return output, nil
}

// checkEditPermission runs all permission gates before editing a file.
func (t *FileEditTool) checkEditPermission(ctx context.Context, relPath, oldStr, newStr string) error {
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
			fmt.Sprintf("Edit external file %s", relPath)); err != nil {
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
				fmt.Sprintf("Edit file %s", relPath)); err != nil {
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
func (t *FileEditTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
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
