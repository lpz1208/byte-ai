package pipeline

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/workspace"
)

var (
	// Matches fenced code blocks that contain JSON: ```json ... ``` or ``` ... ```
	jsonCodeBlockRe = regexp.MustCompile("(?s)```(?:json)?\\s*\\n(.*?)\\n```")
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

// ExtractInt extracts an integer value from a map[string]interface{}.
// Handles both int and float64 types (float64 appears after JSON round-trips).
func ExtractInt(data map[string]interface{}, key string) int {
	if data == nil {
		return 0
	}
	v, ok := data[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return 0
}

// ExtractString safely extracts a string value from a map[string]interface{}.
// Returns "" if the key doesn't exist or the value is not a string.
func ExtractString(data map[string]interface{}, key string) string {
	if data == nil {
		return ""
	}
	v, ok := data[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return fmt.Sprintf("%v", v)
	}
	return s
}

// ExtractStringSlice safely extracts a []string from a map[string]interface{}.
// Handles both []string and []interface{} types.
func ExtractStringSlice(data map[string]interface{}, key string) []string {
	if data == nil {
		return nil
	}
	raw, ok := data[key]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	default:
		return nil
	}
}

// ExtractSubTaskMaps extracts sub-tasks from stage data as []map[string]interface{}.
func ExtractSubTaskMaps(data map[string]interface{}) []map[string]interface{} {
	if data == nil {
		return nil
	}
	raw, ok := data["sub_tasks"]
	if !ok {
		return nil
	}
	switch items := raw.(type) {
	case []map[string]interface{}:
		return items
	case []interface{}:
		result := make([]map[string]interface{}, 0, len(items))
		for _, item := range items {
			if m, ok := item.(map[string]interface{}); ok {
				result = append(result, m)
			}
		}
		return result
	default:
		return nil
	}
}

// FileExtensionForMarkdown maps file extensions to markdown language identifiers.
func FileExtensionForMarkdown(path string) string {
	if idx := strings.LastIndex(path, "."); idx >= 0 {
		ext := path[idx+1:]
		switch ext {
		case "go":
			return "go"
		case "js", "jsx":
			return "javascript"
		case "ts", "tsx":
			return "typescript"
		case "py":
			return "python"
		case "sql":
			return "sql"
		case "yaml", "yml":
			return "yaml"
		case "json":
			return "json"
		case "md":
			return "markdown"
		case "html":
			return "html"
		case "css":
			return "css"
		case "sh", "bash":
			return "bash"
		default:
			return ext
		}
	}
	return ""
}

// InjectCompactionContext appends the compaction summary to the system prompt
// when earlier pipeline stages have been compacted to save context space.
// This ensures downstream stages can still see the summarized history.
func InjectCompactionContext(systemPrompt string, stageData map[string]interface{}) string {
	var sections []string
	if compactionCtx, ok := stageData["_compaction_context"].(string); ok && strings.TrimSpace(compactionCtx) != "" {
		sections = append(sections, "## Previous Pipeline Context (Summarized)\n"+compactionCtx)
	}
	if patternCtx := ExtractString(stageData, "_pattern_skill_context"); strings.TrimSpace(patternCtx) != "" {
		sections = append(sections, "## Matched Requirement Pattern Skills\n"+patternCtx)
	}
	if knowledgeCtx := ExtractString(stageData, "_knowledge_recall_context"); strings.TrimSpace(knowledgeCtx) != "" {
		sections = append(sections, knowledgeCtx)
	}
	if crossCtx := ExtractString(stageData, "_crossstack_facts_context"); strings.TrimSpace(crossCtx) != "" {
		sections = append(sections, crossCtx)
	}
	if len(sections) == 0 {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + strings.Join(sections, "\n\n")
}

// TruncateString truncates s to at most maxLen bytes, appending "..." if
// truncation occurs. If maxLen <= 0, no truncation is performed.
func TruncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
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

// ReadProjectContext reads key project files from the workspace to build a
// context string that downstream stages and LLMs can use. It first reads
// high-priority files (README, package.json, etc.), then fills remaining
// budget with source code files. Returns a formatted markdown string.
func ReadProjectContext(ws *workspace.Workspace, budget int64) string {
	if ws == nil {
		return ""
	}
	if budget <= 0 {
		budget = 20480 // 20 KB default
	}

	// High-priority files to read first
	keyPaths := []string{
		"README.md", "README.txt", "README",
		"package.json", "go.mod", "requirements.txt",
		"pyproject.toml", "Cargo.toml", "pom.xml",
		"config.yaml", "config.yml", "config.json",
		".env.example", "docker-compose.yml",
		"vite.config.js", "vite.config.ts",
		"tsconfig.json",
	}

	var sb strings.Builder
	var totalSize int64

	// Phase 1: read high-priority key files
	for _, path := range keyPaths {
		result, err := ws.ReadFile(path)
		if err != nil || result.Error != "" {
			continue
		}
		contentSize := int64(len(result.Content))
		if totalSize+contentSize > budget {
			content := TruncateString(result.Content, int(budget-totalSize))
			fmt.Fprintf(&sb, "### %s\n```\n%s\n```\n\n", path, content)
			totalSize = budget
			break
		}
		fmt.Fprintf(&sb, "### %s\n```\n%s\n```\n\n", path, result.Content)
		totalSize += contentSize
	}

	// Phase 2: read source code files to fill remaining budget
	sourceExts := []string{".go", ".js", ".ts", ".vue", ".jsx", ".tsx", ".py", ".java", ".rs", ".css", ".html"}
	if totalSize < budget-1024 {
		if content, err := ws.ReadFilesForContext(sourceExts, budget-totalSize); err == nil && content != "" {
			sb.WriteString("### Source Files\n")
			sb.WriteString(content)
		}
	}

	return sb.String()
}

// RepairJSON attempts to fix common JSON formatting errors produced by LLMs.
// It handles: missing commas, trailing commas, single-quoted strings,
// and unbalanced braces. Returns the repaired JSON string.
func RepairJSON(raw string) string {
	raw = fixTrailingCommas(raw)
	raw = fixMissingCommas(raw)
	return fixUnbalancedBraces(raw)
}

func fixTrailingCommas(s string) string {
	re := regexp.MustCompile(`,(\s*[}\]])`)
	return re.ReplaceAllString(s, "$1")
}

func fixMissingCommas(s string) string {
	// Closing quote, newline, opening quote (most common LLM JSON error)
	re := regexp.MustCompile(`("\s*\n\s*")`)
	s = re.ReplaceAllString(s, "\",\n\"")

	// ] or } followed by " on next line
	re2 := regexp.MustCompile(`([}\]])\s*\n\s*(")`)
	s = re2.ReplaceAllString(s, "$1,\n$2")

	// true/false/null/number followed by " on next line
	re3 := regexp.MustCompile(`(\w)\s*\n\s*(")`)
	s = re3.ReplaceAllString(s, "$1,\n$2")

	return s
}

func fixUnbalancedBraces(s string) string {
	var depth int
	inString := false
	escaped := false

	for _, ch := range s {
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inString {
			escaped = true
			continue
		}
		if ch == '"' {
			inString = !inString
			continue
		}
		if inString {
			continue
		}
		if ch == '{' || ch == '[' {
			depth++
		}
		if ch == '}' || ch == ']' {
			depth--
		}
	}

	for depth > 0 {
		s += "}"
		depth--
	}
	return s
}

// ParseJSONRobust tries strict JSON parsing, then repair, and returns the
// first successful result or the last error.
func ParseJSONRobust(raw string, target interface{}) error {
	jsonStr := ExtractJSON(raw)
	if jsonStr == "" {
		return fmt.Errorf("no JSON found in response")
	}

	// Attempt 1: strict parsing
	if err := json.Unmarshal([]byte(jsonStr), target); err == nil {
		return nil
	}

	// Attempt 2: repair common LLM mistakes
	repaired := RepairJSON(jsonStr)
	return json.Unmarshal([]byte(repaired), target)
}

// BeginModelMetrics clears the stage-local model counters.
func BeginModelMetrics(model *eino.GLMChatModel) {
	if model != nil {
		model.ResetMetrics()
	}
}

// AttachModelMetrics stores model usage in stage data for observability APIs.
func AttachModelMetrics(data map[string]interface{}, model *eino.GLMChatModel) map[string]interface{} {
	if data == nil {
		data = make(map[string]interface{})
	}
	if model == nil {
		return data
	}
	metrics := model.MetricsSnapshot()
	data["_tokens"] = metrics.Tokens
	data["_duration_ms"] = metrics.DurationMS
	data["_cost"] = metrics.Cost
	data["_model_calls"] = metrics.Calls
	return data
}
