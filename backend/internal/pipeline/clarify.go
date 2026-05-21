package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

// ClarifyStage analyses raw user input, produces a structured requirement,
// and identifies ambiguities that need human clarification.
type ClarifyStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewClarifyStage constructs a ClarifyStage.
func NewClarifyStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *ClarifyStage {
	return &ClarifyStage{llm: c, ws: ws, cfg: cfg}
}

func (s *ClarifyStage) Name() string    { return "clarify" }
func (s *ClarifyStage) Type() StageType { return StageTypeClarify }
func (s *ClarifyStage) HumanIntervention() *InterventionPoint {
	return &InterventionPoint{
		StageName: "clarify",
		Type:      InterventionInput,
		Message:   "Please answer the clarification questions so the pipeline can proceed.",
	}
}

// Process executes the clarification logic.
func (s *ClarifyStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	// Check context cancellation
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Build workspace context
	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	// Check if this is a resume after human answered clarification questions
	if answers, ok := input.HumanInputs["clarify"]; ok && answers != "" {
		return s.resumeWithAnswers(ctx, input, answers, fileTree)
	}

	// First-pass clarification
	systemPrompt := s.buildSystemPrompt(fileTree)
	prompt := s.buildInitialPrompt(input.UserInput)

	resp, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("clarify: LLM call failed: %w", err)
	}

	// Parse structured output
	data, err := s.parseClarification(resp)
	if err != nil {
		return nil, fmt.Errorf("clarify: parse response: %w", err)
	}

	questions, _ := data["questions"].([]string)
	requiresHuman := len(questions) > 0

	result := fmt.Sprintf("Clarified requirement: %v", data["user_story"])
	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          0.85,
		RequiresHumanReview: requiresHuman,
	}, nil
}

func (s *ClarifyStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("You are an expert requirements analyst. Given a user's natural language request, produce a structured JSON analysis.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return ONLY a JSON object inside a ```json``` code block with these fields:\n")
	sb.WriteString("- user_story: string — concise user story in \"As a <role>, I want <feature>, so that <benefit>\" format\n")
	sb.WriteString("- acceptance_criteria: array of strings — testable criteria\n")
	sb.WriteString("- affected_areas: array of strings — modules/packages that will be touched\n")
	sb.WriteString("- questions: array of strings — clarification questions for ambiguous parts (empty if requirement is clear)\n")
	sb.WriteString("- complexity: string — one of \"trivial\", \"simple\", \"normal\", \"complex\"\n")
	sb.WriteString("  - trivial: single-line change or config tweak\n")
	sb.WriteString("  - simple: one function or small feature, no cross-module impact\n")
	sb.WriteString("  - normal: multi-file changes within one subsystem\n")
	sb.WriteString("  - complex: cross-cutting changes, new APIs, schema migrations\n\n")
	if fileTree != "" {
		sb.WriteString("## Project File Structure\n")
		sb.WriteString("```\n")
		sb.WriteString(TruncateString(fileTree, 4000))
		sb.WriteString("\n```\n\n")
		sb.WriteString("Use the file structure to identify affected_areas accurately.\n")
	}
	return sb.String()
}

func (s *ClarifyStage) buildInitialPrompt(userInput string) string {
	return fmt.Sprintf("Analyse the following requirement and produce a structured JSON analysis:\n\n%s", userInput)
}

func (s *ClarifyStage) resumeWithAnswers(ctx context.Context, input *StageInput, answers, fileTree string) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	systemPrompt := s.buildSystemPrompt(fileTree)
	prompt := fmt.Sprintf(
		"The user originally requested:\n%s\n\nThe system generated these clarification questions:\n%v\n\nThe user provided these answers:\n%s\n\n"+
			"Now produce an UPDATED structured JSON analysis incorporating the answers. The questions array should be EMPTY since all questions have been answered.",
		input.UserInput,
		extractPrevQuestions(input.StageData),
		answers,
	)

	resp, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("clarify: resume LLM call failed: %w", err)
	}

	data, err := s.parseClarification(resp)
	if err != nil {
		return nil, fmt.Errorf("clarify: parse resumed response: %w", err)
	}

	// Clear questions after answers incorporated
	data["questions"] = []string{}

	return &StageOutput{
		Result:              fmt.Sprintf("Clarified requirement (with answers): %v", data["user_story"]),
		Data:                data,
		Confidence:          0.95,
		RequiresHumanReview: false,
	}, nil
}

func (s *ClarifyStage) parseClarification(raw string) (map[string]interface{}, error) {
	jsonStr := ExtractJSON(raw)
	if jsonStr == "" {
		return nil, fmt.Errorf("no JSON found in LLM response")
	}

	var parsed struct {
		UserStory         string   `json:"user_story"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		AffectedAreas     []string `json:"affected_areas"`
		Questions         []string `json:"questions"`
		Complexity        string   `json:"complexity"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	// Validate complexity
	switch parsed.Complexity {
	case "trivial", "simple", "normal", "complex":
		// ok
	default:
		parsed.Complexity = "normal"
	}

	if parsed.AcceptanceCriteria == nil {
		parsed.AcceptanceCriteria = []string{}
	}
	if parsed.AffectedAreas == nil {
		parsed.AffectedAreas = []string{}
	}
	if parsed.Questions == nil {
		parsed.Questions = []string{}
	}

	data := map[string]interface{}{
		"user_story":         parsed.UserStory,
		"acceptance_criteria": parsed.AcceptanceCriteria,
		"affected_areas":     parsed.AffectedAreas,
		"questions":          parsed.Questions,
		"complexity":         parsed.Complexity,
	}
	return data, nil
}

func extractPrevQuestions(stageData map[string]interface{}) []string {
	if stageData == nil {
		return nil
	}
	raw, ok := stageData["questions"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []interface{}:
		var result []string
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
