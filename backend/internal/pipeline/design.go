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
	log.Printf("[Design] ====== 产品设计阶段开始 ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Gather context from clarify stage
	requirement := s.extractRequirement(input)
	acceptanceCriteria := s.extractAcceptanceCriteria(input)
	affectedAreas := s.extractAffectedAreas(input)

	log.Printf("[Design] 需求: %s", truncateLogStr(requirement, 200))
	log.Printf("[Design] 验收标准: %d 项, 涉及区域: %v", len(acceptanceCriteria), affectedAreas)

	// Build workspace context
	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	systemPrompt, prompt, err := s.renderPrompts(requirement, acceptanceCriteria, affectedAreas, fileTree)
	if err != nil {
		log.Printf("[Design] 渲染提示词失败: %v", err)
		return nil, fmt.Errorf("design: render prompts: %w", err)
	}

	log.Printf("[Design] 提示词准备完成: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Design] ====== 开始调用 LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Design] LLM 调用失败: %v", err)
		return nil, fmt.Errorf("design: LLM call failed: %w", err)
	}

	log.Printf("[Design] LLM 响应收到: len=%d", len(resp))

	data := s.parseDesignOutput(resp)

	desc, _ := data["description"].(string)
	log.Printf("[Design] ====== 产品设计阶段完成: %s ======", truncateLogStr(desc, 100))

	return &StageOutput{
		Result:              desc,
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: true,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *DesignStage) renderPrompts(requirement string, criteria, areas []string, fileTree string) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Requirement":        requirement,
			"AcceptanceCriteria": criteria,
			"AffectedAreas":      areas,
			"FileTree":           truncateFileTree(fileTree),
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

func truncateLogStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
