package pipeline

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

func init() {
	RegisterStage("knowledge", func(deps StageDeps) Stage {
		return NewKnowledgeStage(deps.LLM, deps.WS, deps.Cfg)
	})
}

// KnowledgeStage captures patterns from a completed pipeline run and writes
// them to a knowledge file for future reference.
type KnowledgeStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewKnowledgeStage constructs a KnowledgeStage.
func NewKnowledgeStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *KnowledgeStage {
	return &KnowledgeStage{llm: c, ws: ws, cfg: cfg}
}

func (s *KnowledgeStage) Name() string    { return "knowledge" }
func (s *KnowledgeStage) Type() StageType { return StageTypeKnowledge }
func (s *KnowledgeStage) HumanIntervention() *InterventionPoint {
	return nil // knowledge capture is automatic
}

// Process executes the knowledge write-back stage.
func (s *KnowledgeStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Use the pipeline-specific workspace (sandbox) when available,
	// falling back to the global workspace.
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	if ws == nil {
		return nil, fmt.Errorf("knowledge: workspace is nil")
	}

	// Extract patterns from all stage outputs
	patterns := s.extractPatterns(input.StageData)

	// Build knowledge document
	doc := s.buildKnowledgeDocument(input.UserInput, patterns)

	// Ensure .super-individual directory exists
	if err := ws.MkdirAll(".super-individual"); err != nil {
		return nil, fmt.Errorf("knowledge: create directory: %w", err)
	}

	// Write knowledge file
	timestamp := time.Now().Format("2006-01-02T15-04-05")
	knowledgePath := fmt.Sprintf(".super-individual/knowledge-%s.md", timestamp)
	if err := ws.WriteFile(knowledgePath, []byte(doc)); err != nil {
		return nil, fmt.Errorf("knowledge: write file: %w", err)
	}

	// Also append to the cumulative knowledge file
	s.appendToCumulativeKnowledge(ws, doc)

	return &StageOutput{
		Result:        fmt.Sprintf("Knowledge captured to %s", knowledgePath),
		Data:          map[string]interface{}{"knowledge_path": knowledgePath, "patterns": patterns},
		Confidence:    0.9,
		FilesModified: []string{knowledgePath},
	}, nil
}

// knowledgePatterns holds extracted patterns from the pipeline run.
type knowledgePatterns struct {
	RequirementType string
	Complexity      string
	SubTaskCount    int
	FilesModified   []string
	SolutionPattern string
	TestPassed      int
	TestFailed      int
	TestCoverage    float32
}

func (s *KnowledgeStage) extractPatterns(data map[string]interface{}) *knowledgePatterns {
	p := &knowledgePatterns{}

	p.RequirementType = classifyRequirement(ExtractString(data, "user_story"))
	p.Complexity = ExtractString(data, "complexity")

	// Sub-tasks
	subTasks := extractSubTasksSlice(data)
	p.SubTaskCount = len(subTasks)

	// Files modified
	p.FilesModified = ExtractStringSlice(data, "file_paths")
	if len(p.FilesModified) == 0 {
		p.FilesModified = ExtractStringSlice(data, "success_files")
	}

	// Solution pattern: plan -> locate mapping
	p.SolutionPattern = s.buildSolutionPattern(data)

	// Test results
	p.TestPassed = ExtractInt(data, "test_passed_count")
	p.TestFailed = ExtractInt(data, "test_failed_count")
	if p.TestPassed == 0 && p.TestFailed == 0 {
		p.TestFailed = ExtractInt(data, "test_failed")
	}
	testCoverage, _ := data["test_coverage"].(float64)
	p.TestCoverage = float32(testCoverage)

	return p
}

func (s *KnowledgeStage) buildKnowledgeDocument(userInput string, p *knowledgePatterns) string {
	var sb strings.Builder

	sb.WriteString("# Knowledge Entry\n\n")
	sb.WriteString(fmt.Sprintf("**Date**: %s\n", time.Now().Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("**Requirement Type**: %s\n", p.RequirementType))
	sb.WriteString(fmt.Sprintf("**Complexity**: %s\n", p.Complexity))
	sb.WriteString(fmt.Sprintf("**User Input**: %s\n\n", TruncateString(userInput, 200)))

	sb.WriteString("## Solution Pattern\n")
	sb.WriteString(fmt.Sprintf("- Sub-tasks: %d\n", p.SubTaskCount))
	sb.WriteString(fmt.Sprintf("- Files modified: %d\n", len(p.FilesModified)))
	if p.SolutionPattern != "" {
		sb.WriteString(fmt.Sprintf("- Pattern: %s\n", p.SolutionPattern))
	}
	sb.WriteString("\n")

	if len(p.FilesModified) > 0 {
		sb.WriteString("## Modified Files\n")
		for _, f := range p.FilesModified {
			sb.WriteString(fmt.Sprintf("- `%s`\n", f))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Test Results\n")
	sb.WriteString(fmt.Sprintf("- Passed: %d\n", p.TestPassed))
	sb.WriteString(fmt.Sprintf("- Failed: %d\n", p.TestFailed))
	sb.WriteString(fmt.Sprintf("- Coverage: %.1f%%\n\n", p.TestCoverage))

	sb.WriteString("---\n\n")
	return sb.String()
}

func (s *KnowledgeStage) appendToCumulativeKnowledge(ws *workspace.Workspace, doc string) {
	cumulPath := ".super-individual/knowledge.md"

	var existing string
	if result, err := ws.ReadFile(cumulPath); err == nil {
		existing = result.Content
	}

	updated := doc
	if existing != "" {
		updated = existing + "\n" + doc
	}

	// Keep cumulative knowledge under 100KB
	if len(updated) > 100*1024 {
		updated = updated[len(updated)-100*1024:]
	}

	_ = ws.WriteFile(cumulPath, []byte(updated))
}

func (s *KnowledgeStage) buildSolutionPattern(data map[string]interface{}) string {
	subTasks := extractSubTasksSlice(data)
	locations := extractLocationsSlice(data)

	if len(subTasks) == 0 || len(locations) == 0 {
		return ""
	}

	var sb strings.Builder
	for _, t := range subTasks {
		if m, ok := t.(map[string]interface{}); ok {
			title := extractStringFromMapVal(m, "title")
			difficulty := extractStringFromMapVal(m, "difficulty")
			sb.WriteString(fmt.Sprintf("[%s] %s -> ", difficulty, title))
		}
	}

	if sb.Len() > 500 {
		return TruncateString(sb.String(), 500)
	}
	return sb.String()
}

func classifyRequirement(text string) string {
	text = strings.ToLower(text)
	switch {
	case strings.Contains(text, "bug") || strings.Contains(text, "fix") || strings.Contains(text, "error"):
		return "bugfix"
	case strings.Contains(text, "add") || strings.Contains(text, "new") || strings.Contains(text, "create"):
		return "feature"
	case strings.Contains(text, "refactor") || strings.Contains(text, "clean") || strings.Contains(text, "improve"):
		return "refactor"
	case strings.Contains(text, "test") || strings.Contains(text, "spec"):
		return "testing"
	case strings.Contains(text, "perf") || strings.Contains(text, "optim") || strings.Contains(text, "speed"):
		return "performance"
	default:
		return "feature"
	}
}

func extractSubTasksSlice(data map[string]interface{}) []interface{} {
	if data == nil {
		return nil
	}
	raw, ok := data["sub_tasks"]
	if !ok {
		return nil
	}
	tasks, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	return tasks
}

func extractLocationsSlice(data map[string]interface{}) []interface{} {
	if data == nil {
		return nil
	}
	raw, ok := data["locations"]
	if !ok {
		return nil
	}
	locs, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	return locs
}

func extractStringFromMapVal(m map[string]interface{}, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return fmt.Sprintf("%v", v)
	}
	return s
}
