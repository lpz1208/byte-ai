package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// ReviewStage performs automated code review on generated code.
// It checks for style compliance, security issues, performance, and maintainability.
type ReviewStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewReviewStage constructs a ReviewStage.
func NewReviewStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *ReviewStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("review")
	return &ReviewStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
}

func (s *ReviewStage) Name() string    { return "review" }
func (s *ReviewStage) Type() StageType { return StageTypeReview }
func (s *ReviewStage) HumanIntervention() *InterventionPoint {
	return nil // review is automated
}

// Process executes the code review stage.
func (s *ReviewStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Review] ====== review stage start ======")
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Collect generated code and test results
	generatedFiles := extractGeneratedFilesFromData(input.StageData)
	testResults := extractTestResultsSummary(input.StageData, s.cfg.Context.ReviewStringMax)

	// If no generated_files from the pipeline, try reading actual files from workspace
	// (e.g. for tasks like "summarize this project" where no code was modified)
	if len(generatedFiles) == 0 {
		ws := input.Workspace
		if ws == nil {
			ws = s.ws
		}
		if ws != nil {
			projectContext := ReadProjectContext(ws, 20480)
			if projectContext != "" {
				// Build a synthetic generated_files map from project context
				generatedFiles = map[string]string{
					"project_context": projectContext,
				}
			}
		}
	}

	log.Printf("[Review] files=%d, test_results=%s", len(generatedFiles), TruncateString(testResults, s.cfg.Context.LogPreviewMax))

	if len(generatedFiles) == 0 {
		log.Printf("[Review] no files to review, skipping")
		return &StageOutput{
			Result:     "No files to review",
			Data:       make(map[string]interface{}),
			Confidence: 1.0,
		}, nil
	}

	systemPrompt, prompt, err := s.renderPrompts(generatedFiles, testResults, input)
	if err != nil {
		log.Printf("[Review] prompt render failed: %v", err)
		return nil, fmt.Errorf("review: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Review] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Review] ====== calling LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Review] LLM call failed: %v", err)
		return nil, fmt.Errorf("review: LLM call failed: %w", err)
	}

	log.Printf("[Review] LLM response received: len=%d", len(resp))

	data := s.parseReviewOutput(resp)
	data = AttachModelMetrics(data, s.einoModel)

	// Calculate confidence based on review results
	issues, _ := data["issues"].([]interface{})
	confidence := float32(0.9)
	if len(issues) > 0 {
		confidence = 0.9 - float32(len(issues))*0.1
		if confidence < 0.3 {
			confidence = 0.3
		}
	}

	log.Printf("[Review] ====== review stage complete: issues=%d, confidence=%.2f ======", len(issues), confidence)

	return &StageOutput{
		Result:              fmt.Sprintf("Code review completed: %d issues found", len(issues)),
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: false,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *ReviewStage) renderPrompts(files map[string]string, testSummary string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Files":             files,
			"TestSummary":       testSummary,
			"CompactionContext": ExtractString(input.StageData, "_compaction_context"),
		}
		sys, err := s.skill.RenderSystemPrompt(data)
		if err != nil {
			return "", "", err
		}
		usr, err := s.skill.RenderUserPrompt(data)
		if err != nil {
			return "", "", err
		}
		return sys, usr, nil
	}
	return s.buildSystemPrompt(), s.buildPrompt(files, testSummary), nil
}

func (s *ReviewStage) buildSystemPrompt() string {
	var sb strings.Builder
	sb.WriteString("You are an expert code reviewer. Analyze the provided code for:\n\n")
	sb.WriteString("1. **Code Style**: Does the code follow consistent style patterns? Are naming conventions appropriate?\n")
	sb.WriteString("2. **Security**: Are there any security vulnerabilities (SQL injection, XSS, path traversal, etc.)?\n")
	sb.WriteString("3. **Performance**: Are there obvious performance issues (N+1 queries, unnecessary allocations, missing indexes)?\n")
	sb.WriteString("4. **Maintainability**: Is the code readable? Are functions appropriately sized? Is error handling correct?\n")
	sb.WriteString("5. **Correctness**: Does the code correctly implement the required functionality?\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return a JSON object inside ```json``` with:\n")
	sb.WriteString("- summary: string - overall assessment (2-3 sentences)\n")
	sb.WriteString("- score: number - quality score from 0.0 to 1.0\n")
	sb.WriteString("- issues: array of objects with {severity: \"critical\"|\"warning\"|\"info\", file, line, description, suggestion}\n")
	sb.WriteString("- approved: boolean - whether the code passes review\n")
	return sb.String()
}

func (s *ReviewStage) buildPrompt(files map[string]string, testSummary string) string {
	var sb strings.Builder
	sb.WriteString("Review the following generated code:\n\n")

	for path, content := range files {
		sb.WriteString(fmt.Sprintf("### %s\n```%s\n%s\n```\n\n", path, fileExtension(path), content))
	}

	if testSummary != "" {
		sb.WriteString("### Test Results\n")
		sb.WriteString(testSummary)
		sb.WriteString("\n")
	}

	sb.WriteString("Provide your code review in the specified JSON format.\n")
	return sb.String()
}

func (s *ReviewStage) parseReviewOutput(raw string) map[string]interface{} {
	jsonStr := ExtractJSON(raw)

	var parsed struct {
		Summary string  `json:"summary"`
		Score   float32 `json:"score"`
		Issues  []struct {
			Severity    string `json:"severity"`
			File        string `json:"file"`
			Line        int    `json:"line"`
			Description string `json:"description"`
			Suggestion  string `json:"suggestion"`
		} `json:"issues"`
		Approved bool `json:"approved"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return map[string]interface{}{
			"summary":  TruncateString(raw, s.cfg.Context.ContentMax),
			"score":    float32(0.7),
			"issues":   []interface{}{},
			"approved": true,
		}
	}

	issues := make([]interface{}, 0, len(parsed.Issues))
	for _, iss := range parsed.Issues {
		issues = append(issues, map[string]interface{}{
			"severity":    iss.Severity,
			"file":        iss.File,
			"line":        iss.Line,
			"description": iss.Description,
			"suggestion":  iss.Suggestion,
		})
	}

	return map[string]interface{}{
		"summary":  parsed.Summary,
		"score":    parsed.Score,
		"issues":   issues,
		"approved": parsed.Approved,
	}
}

func extractGeneratedFilesFromData(data map[string]interface{}) map[string]string {
	if data == nil {
		return nil
	}
	raw, ok := data["generated_files"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case map[string]string:
		return v
	case map[string]interface{}:
		result := make(map[string]string, len(v))
		for k, val := range v {
			if s, ok := val.(string); ok {
				result[k] = s
			}
		}
		return result
	default:
		return nil
	}
}

func extractTestResultsSummary(data map[string]interface{}, maxLen int) string {
	if data == nil {
		return ""
	}
	raw, ok := data["test_output"]
	if !ok {
		return ""
	}
	str, ok := raw.(string)
	if !ok {
		return fmt.Sprintf("%v", raw)
	}
	return TruncateString(str, maxLen)
}

func fileExtension(path string) string {
	if idx := strings.LastIndex(path, "."); idx >= 0 {
		ext := path[idx+1:]
		// Map to language identifiers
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
		default:
			return ext
		}
	}
	return ""
}
