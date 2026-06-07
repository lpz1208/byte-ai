package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// KnowledgeEntry represents a structured knowledge record.
type KnowledgeEntry struct {
	ID             int64    `json:"id"`
	WorkspaceID    string   `json:"workspace_id"`
	PipelineID     string   `json:"pipeline_id"`
	RequirementType string  `json:"requirement_type"`
	Complexity     string   `json:"complexity"`
	UserInput      string   `json:"user_input"`
	SolutionPattern string  `json:"solution_pattern"`
	FilesModified  []string `json:"files_modified"`
	FullContent    string   `json:"full_content"`
	CreatedAt      time.Time `json:"created_at"`
}

// KnowledgeHit mirrors pipeline.KnowledgeHit for search results.
type KnowledgeHit struct {
	Title   string   `json:"title"`
	Snippet string   `json:"snippet"`
	Score   int      `json:"score"`
	Files   []string `json:"files,omitempty"`
}

// KnowledgeStore persists and searches knowledge entries in SQLite with FTS5.
type KnowledgeStore struct {
	db *sql.DB
}

// NewKnowledgeStore creates a new KnowledgeStore backed by the given database.
func NewKnowledgeStore(db *sql.DB) *KnowledgeStore {
	return &KnowledgeStore{db: db}
}

// Store saves a knowledge entry to the database and updates the FTS index.
func (s *KnowledgeStore) Store(entry *KnowledgeEntry) (int64, error) {
	if entry == nil {
		return 0, fmt.Errorf("cannot store nil KnowledgeEntry")
	}

	filesJSON, err := json.Marshal(entry.FilesModified)
	if err != nil {
		filesJSON = []byte("[]")
	}

	result, err := s.db.Exec(`
		INSERT INTO knowledge_entries
			(workspace_id, pipeline_id, requirement_type, complexity,
			 user_input, solution_pattern, files_modified, full_content, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.WorkspaceID, entry.PipelineID, entry.RequirementType, entry.Complexity,
		entry.UserInput, entry.SolutionPattern, string(filesJSON),
		entry.FullContent, entry.CreatedAt)
	if err != nil {
		return 0, fmt.Errorf("store knowledge entry: %w", err)
	}

	id, _ := result.LastInsertId()

	// Update FTS index.
	s.db.Exec(`
		INSERT INTO knowledge_fts (rowid, user_input, solution_pattern, files_modified)
		VALUES (?, ?, ?, ?)
	`, id, entry.UserInput, entry.SolutionPattern, string(filesJSON))

	return id, nil
}

// Recall searches knowledge entries using FTS5 full-text search.
// It returns the top maxHits results ranked by relevance.
func (s *KnowledgeStore) Recall(query string, workspaceID string, maxHits int) []KnowledgeHit {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	if maxHits <= 0 {
		maxHits = 3
	}

	// Build FTS5 query: escape special characters, join words with AND.
	ftsQuery := buildFTSQuery(query)

	var rows *sql.Rows
	var err error

	if workspaceID != "" {
		rows, err = s.db.Query(`
			SELECT ke.id, ke.user_input, ke.solution_pattern, ke.files_modified, ke.full_content,
			       rank
			FROM knowledge_fts kf
			JOIN knowledge_entries ke ON ke.id = kf.rowid
			WHERE knowledge_fts MATCH ? AND ke.workspace_id = ?
			ORDER BY rank
			LIMIT ?
		`, ftsQuery, workspaceID, maxHits)
	} else {
		rows, err = s.db.Query(`
			SELECT ke.id, ke.user_input, ke.solution_pattern, ke.files_modified, ke.full_content,
			       rank
			FROM knowledge_fts kf
			JOIN knowledge_entries ke ON ke.id = kf.rowid
			WHERE knowledge_fts MATCH ?
			ORDER BY rank
			LIMIT ?
		`, ftsQuery, maxHits)
	}

	if err != nil {
		// FTS5 match failed (possibly no results or syntax issue) — try fallback.
		return s.fallbackRecall(query, workspaceID, maxHits)
	}
	defer rows.Close()

	var hits []KnowledgeHit
	for rows.Next() {
		var id int64
		var userInput, solutionPattern, filesJSON, fullContent string
		var rank float64

		if err := rows.Scan(&id, &userInput, &solutionPattern, &filesJSON, &fullContent, &rank); err != nil {
			continue
		}

		var files []string
		json.Unmarshal([]byte(filesJSON), &files)

		// Convert FTS rank to a positive score (FTS5 rank is negative for better matches).
		score := int(-rank * 100)
		if score < 1 {
			score = 1
		}

		title := userInput
		if title == "" {
			title = "Knowledge Entry"
		}

		snippet := fullContent
		if len(snippet) > 900 {
			snippet = snippet[:900]
		}

		hits = append(hits, KnowledgeHit{
			Title:   title,
			Snippet: snippet,
			Score:   score,
			Files:   files,
		})
	}

	return hits
}

// fallbackRecall does a simple LIKE-based search when FTS5 fails.
func (s *KnowledgeStore) fallbackRecall(query string, workspaceID string, maxHits int) []KnowledgeHit {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil
	}

	// Build LIKE clauses for each keyword.
	var conditions []string
	var args []interface{}
	for _, kw := range keywords {
		conditions = append(conditions, "(user_input LIKE ? OR solution_pattern LIKE ? OR full_content LIKE ?)")
		pattern := "%" + kw + "%"
		args = append(args, pattern, pattern, pattern)
	}

	where := strings.Join(conditions, " OR ")

	if workspaceID != "" {
		where = "(" + where + ") AND workspace_id = ?"
		args = append(args, workspaceID)
	}

	querySQL := fmt.Sprintf(`
		SELECT id, user_input, solution_pattern, files_modified, full_content
		FROM knowledge_entries
		WHERE %s
		ORDER BY created_at DESC
		LIMIT ?
	`, where)
	args = append(args, maxHits)

	rows, err := s.db.Query(querySQL, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var hits []KnowledgeHit
	for rows.Next() {
		var id int64
		var userInput, solutionPattern, filesJSON, fullContent string
		if err := rows.Scan(&id, &userInput, &solutionPattern, &filesJSON, &fullContent); err != nil {
			continue
		}

		var files []string
		json.Unmarshal([]byte(filesJSON), &files)

		// Score based on keyword match count.
		score := 0
		lower := strings.ToLower(fullContent)
		for _, kw := range keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				score++
			}
		}
		if score == 0 {
			continue
		}

		title := userInput
		if title == "" {
			title = "Knowledge Entry"
		}
		snippet := fullContent
		if len(snippet) > 900 {
			snippet = snippet[:900]
		}

		hits = append(hits, KnowledgeHit{
			Title:   title,
			Snippet: snippet,
			Score:   score,
			Files:   files,
		})
	}

	return hits
}

// buildFTSQuery converts a natural language query to an FTS5-compatible query.
func buildFTSQuery(query string) string {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return ""
	}
	// Join with AND for stricter matching; escape quotes.
	var parts []string
	for _, kw := range keywords {
		kw = strings.ReplaceAll(kw, `"`, `""`)
		parts = append(parts, `"`+kw+`"`)
	}
	return strings.Join(parts, " AND ")
}

// extractKeywords extracts meaningful keywords from text.
func extractKeywords(text string) []string {
	// Simple keyword extraction: split by spaces and common delimiters.
	// Keep tokens with length >= 2 (Chinese characters count as 1 rune each).
	stopWords := map[string]bool{
		"the": true, "and": true, "for": true, "with": true,
		"this": true, "that": true, "from": true, "using": true,
		"一个": true, "需要": true, "新增": true, "添加": true,
		"修改": true, "实现": true, "功能": true,
	}

	var keywords []string
	seen := map[string]bool{}

	// Split by whitespace and punctuation.
	for _, token := range splitTokens(text) {
		token = strings.TrimSpace(strings.ToLower(token))
		if len(token) < 2 || stopWords[token] || seen[token] {
			continue
		}
		seen[token] = true
		keywords = append(keywords, token)
	}

	// Limit to reasonable number of FTS terms.
	if len(keywords) > 10 {
		keywords = keywords[:10]
	}

	return keywords
}

// splitTokens splits text into tokens (Chinese chars, English words, numbers).
func splitTokens(text string) []string {
	var tokens []string
	var current []rune

	for _, r := range text {
		switch {
		case isCJK(r):
			// Flush accumulated Latin/number token.
			if len(current) > 0 {
				tokens = append(tokens, string(current))
				current = nil
			}
			tokens = append(tokens, string(r))
		case isWordChar(r):
			current = append(current, r)
		default:
			if len(current) > 0 {
				tokens = append(tokens, string(current))
				current = nil
			}
		}
	}
	if len(current) > 0 {
		tokens = append(tokens, string(current))
	}

	return tokens
}

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF)
}

func isWordChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}
