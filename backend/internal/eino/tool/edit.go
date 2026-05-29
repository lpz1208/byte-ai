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
	workspace *workspace.Workspace
}

func NewFileEditTool(ws *workspace.Workspace) *FileEditTool {
	return &FileEditTool{workspace: ws}
}

func (t *FileEditTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "file_edit",
		Desc: "Performs exact string replacements in files with fuzzy matching fallback",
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

	filePath := params.FilePath
	if !filepath.IsAbs(filePath) && t.workspace != nil {
		filePath = filepath.Join(t.workspace.Root(), filePath)
	}

	contentBytes, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}
	content := string(contentBytes)

	newContent, err := Replace(content, params.OldString, params.NewString, params.ReplaceAll)
	if err != nil {
		return "", err
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	if err := os.WriteFile(filePath, []byte(newContent), 0644); err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}

	return fmt.Sprintf("Successfully edited file %s", filePath), nil
}
