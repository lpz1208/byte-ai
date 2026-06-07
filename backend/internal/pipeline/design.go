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

// DesignStage produces a product design blueprint from clarified requirements.
type DesignStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewDesignStage constructs a DesignStage.
func NewDesignStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *DesignStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("design")
	return &DesignStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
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
	log.Printf("[Design] ====== design stage start ======")
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Gather context from clarify stage
	requirement := ExtractString(input.StageData, "user_story")
	if requirement == "" {
		requirement = input.UserInput
	}
	acceptanceCriteria := ExtractStringSlice(input.StageData, "acceptance_criteria")
	affectedAreas := ExtractStringSlice(input.StageData, "affected_areas")

	log.Printf("[Design] requirement: %s", TruncateString(requirement, s.cfg.Context.LogPreviewMax))
	log.Printf("[Design] acceptance_criteria=%d, affected_areas=%v", len(acceptanceCriteria), affectedAreas)

	// Build workspace context
	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	systemPrompt, prompt, err := s.renderPrompts(requirement, acceptanceCriteria, affectedAreas, fileTree, input)
	if err != nil {
		log.Printf("[Design] prompt render failed: %v", err)
		return nil, fmt.Errorf("design: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Design] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Design] ====== calling LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Design] LLM call failed: %v", err)
		return nil, fmt.Errorf("design: LLM call failed: %w", err)
	}

	log.Printf("[Design] LLM response received: len=%d", len(resp))

	data := s.parseDesignOutput(resp)

	// Keep design descriptive only. File generation belongs to locate/generate
	// after concrete target paths are known and can be reviewed.

	desc, _ := data["description"].(string)
	data = AttachModelMetrics(data, s.einoModel)
	log.Printf("[Design] ====== design stage complete: %s ======", TruncateString(desc, s.cfg.Context.LogPreviewMax))

	return &StageOutput{
		Result:              desc,
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: true,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *DesignStage) renderPrompts(requirement string, criteria, areas []string, fileTree string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Requirement":        requirement,
			"AcceptanceCriteria": criteria,
			"AffectedAreas":      areas,
			"FileTree":           truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
			"CompactionContext":  ExtractString(input.StageData, "_compaction_context"),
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
	return s.buildSystemPrompt(fileTree), s.buildPrompt(requirement, criteria, areas), nil
}

func (s *DesignStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("You are a senior product designer. Given a clarified requirement, produce a detailed product design blueprint.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return a JSON object inside ```json``` with these fields:\n")
	sb.WriteString("- description: string - feature description (2-3 sentences)\n")
	sb.WriteString("- ux_flow: array of strings - ordered user experience steps\n")
	sb.WriteString("- ui_components: array of objects with {name, description, interactions}\n")
	sb.WriteString("- acceptance_criteria: array of strings - refined from input\n")
	sb.WriteString("- edge_cases: array of strings - error scenarios and edge cases\n")
	sb.WriteString("- data_requirements: array of strings - data needed for the feature\n\n")
	if fileTree != "" {
		sb.WriteString("## Project Structure\n```\n")
		sb.WriteString(TruncateString(fileTree, s.cfg.Context.FileTreeMax))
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
		Description        string        `json:"description"`
		UXFlow             []string      `json:"ux_flow"`
		UIComponents       []interface{} `json:"ui_components"`
		AcceptanceCriteria []string      `json:"acceptance_criteria"`
		EdgeCases          []string      `json:"edge_cases"`
		DataRequirements   []string      `json:"data_requirements"`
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
			"description":         parsed.Description,
			"ux_flow":             parsed.UXFlow,
			"ui_components":       parsed.UIComponents,
			"acceptance_criteria": parsed.AcceptanceCriteria,
			"edge_cases":          parsed.EdgeCases,
			"data_requirements":   parsed.DataRequirements,
		}
	}

	// Fallback: use raw text as description
	return map[string]interface{}{
		"description":         TruncateString(raw, s.cfg.Context.ContentMax),
		"ux_flow":             []string{},
		"ui_components":       []interface{}{},
		"acceptance_criteria": []string{},
		"edge_cases":          []string{},
		"data_requirements":   []string{},
	}
}
