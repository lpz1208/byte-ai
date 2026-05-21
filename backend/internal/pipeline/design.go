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

// DesignStage produces a product design blueprint from clarified requirements.
type DesignStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewDesignStage constructs a DesignStage.
func NewDesignStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *DesignStage {
	return &DesignStage{llm: c, ws: ws, cfg: cfg}
}

func (s *DesignStage) Name() string    { return "design" }
func (s *DesignStage) Type() StageType { return StageTypeDesign }
func (s *DesignStage) HumanIntervention() *InterventionPoint {
	return &InterventionPoint{
		StageName: "design",
		Type:      InterventionApprove,
		Message:   "Please review and approve the product design before implementation planning begins.",
	}
}

// Process executes the design stage.
func (s *DesignStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Gather context from clarify stage
	requirement := s.extractRequirement(input)
	acceptanceCriteria := s.extractAcceptanceCriteria(input)
	affectedAreas := s.extractAffectedAreas(input)

	// Build workspace context
	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	systemPrompt := s.buildSystemPrompt(fileTree)
	prompt := s.buildPrompt(requirement, acceptanceCriteria, affectedAreas)

	resp, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("design: LLM call failed: %w", err)
	}

	data := s.parseDesignOutput(resp)

	return &StageOutput{
		Result:              data["description"].(string),
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: true,
	}, nil
}

func (s *DesignStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("You are a senior product designer. Given a clarified requirement, produce a detailed product design blueprint.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return a JSON object inside ```json``` with these fields:\n")
	sb.WriteString("- description: string — feature description (2-3 sentences)\n")
	sb.WriteString("- ux_flow: array of strings — ordered user experience steps\n")
	sb.WriteString("- ui_components: array of objects with {name, description, interactions}\n")
	sb.WriteString("- acceptance_criteria: array of strings — refined from input\n")
	sb.WriteString("- edge_cases: array of strings — error scenarios and edge cases\n")
	sb.WriteString("- data_requirements: array of strings — data needed for the feature\n\n")
	if fileTree != "" {
		sb.WriteString("## Project Structure\n```\n")
		sb.WriteString(TruncateString(fileTree, 4000))
		sb.WriteString("\n```\n")
	}
	return sb.String()
}

func (s *DesignStage) buildPrompt(requirement string, criteria, areas []string) string {
	var sb strings.Builder
	sb.WriteString("Design a solution for the following requirement:\n\n")
	sb.WriteString(fmt.Sprintf("### Requirement\n%s\n\n", requirement))
	if len(criteria) > 0 {
		sb.WriteString("### Acceptance Criteria\n")
		for i, c := range criteria {
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, c))
		}
		sb.WriteString("\n")
	}
	if len(areas) > 0 {
		sb.WriteString("### Affected Areas\n")
		sb.WriteString(strings.Join(areas, ", "))
		sb.WriteString("\n")
	}
	return sb.String()
}

func (s *DesignStage) parseDesignOutput(raw string) map[string]interface{} {
	jsonStr := ExtractJSON(raw)

	var parsed struct {
		Description       string                 `json:"description"`
		UXFlow            []string               `json:"ux_flow"`
		UIComponents      []interface{}          `json:"ui_components"`
		AcceptanceCriteria []string              `json:"acceptance_criteria"`
		EdgeCases         []string               `json:"edge_cases"`
		DataRequirements  []string               `json:"data_requirements"`
	}

	// Try structured parse
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err == nil && parsed.Description != "" {
		if parsed.UXFlow == nil {
			parsed.UXFlow = []string{}
		}
		if parsed.UIComponents == nil {
			parsed.UIComponents = []interface{}{}
		}
		if parsed.AcceptanceCriteria == nil {
			parsed.AcceptanceCriteria = []string{}
		}
		if parsed.EdgeCases == nil {
			parsed.EdgeCases = []string{}
		}
		if parsed.DataRequirements == nil {
			parsed.DataRequirements = []string{}
		}
		return map[string]interface{}{
			"description":        parsed.Description,
			"ux_flow":            parsed.UXFlow,
			"ui_components":      parsed.UIComponents,
			"acceptance_criteria": parsed.AcceptanceCriteria,
			"edge_cases":         parsed.EdgeCases,
			"data_requirements":  parsed.DataRequirements,
		}
	}

	// Fallback: use raw text as description
	return map[string]interface{}{
		"description":        TruncateString(raw, 500),
		"ux_flow":            []string{},
		"ui_components":      []interface{}{},
		"acceptance_criteria": []string{},
		"edge_cases":         []string{},
		"data_requirements":  []string{},
	}
}

func (s *DesignStage) extractRequirement(input *StageInput) string {
	if input.StageData != nil {
		if v, ok := input.StageData["user_story"]; ok {
			if str, ok := v.(string); ok && str != "" {
				return str
			}
		}
	}
	return input.UserInput
}

func (s *DesignStage) extractAcceptanceCriteria(input *StageInput) []string {
	if input.StageData == nil {
		return nil
	}
	raw, ok := input.StageData["acceptance_criteria"]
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

func (s *DesignStage) extractAffectedAreas(input *StageInput) []string {
	if input.StageData == nil {
		return nil
	}
	raw, ok := input.StageData["affected_areas"]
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
