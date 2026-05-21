package pipeline

import (
	"regexp"
	"strings"

	"github.com/super-individual/backend/internal/workspace"
)

var (
	// Matches fenced code blocks that contain JSON: ```json ... ``` or ``` ... ```
	jsonCodeBlockRe = regexp.MustCompile("(?s)```(?:json)?\\s*\\n(.*?)\\n```")

	// Matches file path markers like <<<FILE: path/to/file>>> or <<<FILE:path>>>
	fileMarkerRe = regexp.MustCompile(`<<<FILE:\s*(.+?)>>>`)

	// Matches numbered list items: "1. something" or "1) something"
	numberedListRe = regexp.MustCompile(`(?m)^\s*\d+[\.\)]\s+(.+)$`)
)

// ExtractJSON extracts the first JSON block from text that may be wrapped in
// markdown code fences. Returns the raw text unchanged if no code block is
// found.
func ExtractJSON(text string) string {
	m := jsonCodeBlockRe.FindStringSubmatch(text)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return strings.TrimSpace(text)
}

// ExtractFiles extracts file paths from LLM output text. It recognises the
// <<<FILE: path>>> marker pattern and also falls back to fenced code blocks
// with a filename header (```path).
func ExtractFiles(text string) []string {
	seen := make(map[string]bool)
	var paths []string

	// Primary: <<<FILE: path>>> markers
	for _, m := range fileMarkerRe.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 {
			p := strings.TrimSpace(m[1])
			if p != "" && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}

	// Secondary: ```path style (lines that start a code fence with a path)
	fencedPathRe := regexp.MustCompile("(?m)^```([\\w./_-]+[\\w])\\s*$")
	for _, m := range fencedPathRe.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 {
			p := strings.TrimSpace(m[1])
			// Skip common language identifiers
			if p == "json" || p == "go" || p == "python" || p == "yaml" || p == "bash" || p == "sh" || p == "sql" || p == "diff" || p == "toml" || p == "xml" || p == "html" || p == "css" || p == "javascript" || p == "typescript" || p == "java" || p == "rust" {
				continue
			}
			if p != "" && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}

	return paths
}

// ExtractNumberedList extracts items from a numbered list in the text.
// It matches patterns like "1. item" or "1) item".
func ExtractNumberedList(text string) []string {
	matches := numberedListRe.FindAllStringSubmatch(text, -1)
	var items []string
	for _, m := range matches {
		if len(m) >= 2 {
			items = append(items, strings.TrimSpace(m[1]))
		}
	}
	return items
}

// TruncateString truncates s to at most maxLen bytes, appending "..." if
// truncation occurs.
func TruncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

// MergeMaps merges multiple maps into a single map. Later maps overwrite
// earlier keys. Nil maps are skipped.
func MergeMaps(maps ...map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})
	for _, m := range maps {
		if m == nil {
			continue
		}
		for k, v := range m {
			result[k] = v
		}
	}
	return result
}

// ReadOriginalFiles reads the specified files from the workspace up to
// maxBytes total. It delegates to workspace.ReadMultipleFiles and converts
// the results into a simple path-to-content map.
func ReadOriginalFiles(ws *workspace.Workspace, paths []string, maxBytes int) map[string]string {
	if ws == nil {
		return make(map[string]string)
	}
	results := ws.ReadMultipleFiles(paths, int64(maxBytes))
	out := make(map[string]string, len(results))
	for _, r := range results {
		if r.Error == "" {
			out[r.Path] = r.Content
		}
	}
	return out
}
