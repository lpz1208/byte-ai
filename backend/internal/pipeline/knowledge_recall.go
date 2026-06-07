package pipeline

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/super-individual/backend/internal/workspace"
)

// KnowledgeHit is a recalled historical solution snippet.
type KnowledgeHit struct {
	Title   string   `json:"title"`
	Snippet string   `json:"snippet"`
	Score   int      `json:"score"`
	Files   []string `json:"files,omitempty"`
}

// RecallKnowledge finds similar historical knowledge entries in the workspace.
func RecallKnowledge(ws *workspace.Workspace, requirement string, maxHits int) []KnowledgeHit {
	if ws == nil || strings.TrimSpace(requirement) == "" {
		return nil
	}
	if maxHits <= 0 {
		maxHits = 3
	}
	result, err := ws.ReadFile(".super-individual/knowledge.md")
	if err != nil || result.Error != "" || strings.TrimSpace(result.Content) == "" {
		return nil
	}
	entries := splitKnowledgeEntries(result.Content)
	keywords := keywordsForRecall(requirement)
	var hits []KnowledgeHit
	for _, entry := range entries {
		score := scoreKnowledge(entry, keywords)
		if score == 0 {
			continue
		}
		hits = append(hits, KnowledgeHit{
			Title:   firstHeading(entry),
			Snippet: TruncateString(strings.TrimSpace(entry), 900),
			Score:   score,
			Files:   extractKnowledgeFiles(entry),
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}
	return hits
}

func KnowledgeHitsContext(hits []KnowledgeHit) string {
	if len(hits) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Recalled historical solution patterns\n")
	for _, h := range hits {
		sb.WriteString(fmt.Sprintf("- %s (score=%d)\n", h.Title, h.Score))
		if len(h.Files) > 0 {
			sb.WriteString(fmt.Sprintf("  Files: %s\n", strings.Join(h.Files, ", ")))
		}
		sb.WriteString("  Snippet: ")
		sb.WriteString(strings.ReplaceAll(TruncateString(h.Snippet, 260), "\n", " "))
		sb.WriteString("\n")
	}
	return sb.String()
}

func splitKnowledgeEntries(content string) []string {
	parts := regexp.MustCompile(`(?m)^# Knowledge Entry\s*$`).Split(content, -1)
	var entries []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			entries = append(entries, "# Knowledge Entry\n"+p)
		}
	}
	if len(entries) == 0 && strings.TrimSpace(content) != "" {
		entries = []string{content}
	}
	return entries
}

func keywordsForRecall(text string) []string {
	text = strings.ToLower(text)
	re := regexp.MustCompile(`[\p{Han}A-Za-z0-9_]+`)
	raw := re.FindAllString(text, -1)
	var out []string
	seen := map[string]bool{}
	stop := map[string]bool{"the": true, "and": true, "for": true, "with": true, "this": true, "that": true, "一个": true, "需要": true, "新增": true}
	for _, w := range raw {
		w = strings.TrimSpace(w)
		if len([]rune(w)) < 2 || stop[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

func scoreKnowledge(entry string, keywords []string) int {
	lower := strings.ToLower(entry)
	score := 0
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			score++
		}
	}
	return score
}

func firstHeading(entry string) string {
	for _, line := range strings.Split(entry, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "**User Input**:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "**User Input**:"))
		}
	}
	return "Knowledge Entry"
}

func extractKnowledgeFiles(entry string) []string {
	var files []string
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(entry, -1) {
		if len(m) > 1 && strings.Contains(m[1], ".") {
			files = append(files, m[1])
		}
	}
	return unique(files)
}
