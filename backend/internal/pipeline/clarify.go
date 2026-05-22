package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// ClarifyStage analyses raw user input, produces a structured requirement,
// and identifies ambiguities that need human clarification.
type ClarifyStage struct {
	llm   *llm.Client
	ws    *workspace.Workspace
	cfg   *config.Config
	skill *skill.Skill
}

// NewClarifyStage constructs a ClarifyStage.
func NewClarifyStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *ClarifyStage {
	return &ClarifyStage{llm: c, ws: ws, cfg: cfg, skill: s}
}

func (s *ClarifyStage) Name() string    { return "clarify" }
func (s *ClarifyStage) Type() StageType { return StageTypeClarify }
func (s *ClarifyStage) HumanIntervention() *InterventionPoint {
	msg := "请回答澄清问题以便流水线继续执行。"
	if s.skill != nil && s.skill.Intervention != nil && s.skill.Intervention.Message != "" {
		msg = s.skill.Intervention.Message
	}
	return &InterventionPoint{
		StageName: "clarify",
		Type:      InterventionInput,
		Message:   msg,
	}
}

// Process executes the clarification logic.
func (s *ClarifyStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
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

	// Render prompts from skill or fallback to hardcoded
	systemPrompt, userPrompt, err := s.renderPrompts(map[string]any{
		"UserInput": input.UserInput,
		"FileTree":  truncateFileTree(fileTree),
	})
	if err != nil {
		return nil, fmt.Errorf("clarify: render prompts: %w", err)
	}

	resp, _, err := s.llm.Chat(userPrompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("clarify: LLM call failed: %w", err)
	}

	data, err := s.parseClarification(resp)
	if err != nil {
		return nil, fmt.Errorf("clarify: parse response: %w", err)
	}

	questions, _ := data["questions"].([]string)
	requiresHuman := len(questions) > 0

	result := fmt.Sprintf("需求分析完成: %v", data["user_story"])
	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          0.85,
		RequiresHumanReview: requiresHuman,
	}, nil
}

func (s *ClarifyStage) resumeWithAnswers(ctx context.Context, input *StageInput, answers, fileTree string) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	tplData := map[string]any{
		"UserInput": input.UserInput,
		"FileTree":  truncateFileTree(fileTree),
		"Questions":  fmt.Sprintf("%v", extractPrevQuestions(input.StageData)),
		"Answers":   answers,
	}

	var systemPrompt, prompt string
	var err error

	if s.skill != nil {
		systemPrompt, err = s.skill.RenderSystemPrompt(tplData)
		if err != nil {
			return nil, fmt.Errorf("clarify: render system prompt: %w", err)
		}
		prompt, err = s.skill.RenderResumePrompt(tplData)
		if err != nil {
			return nil, fmt.Errorf("clarify: render resume prompt: %w", err)
		}
	} else {
		systemPrompt = s.buildSystemPrompt(fileTree)
		prompt = fmt.Sprintf(
			"用户最初的需求：\n%s\n\n系统生成了以下澄清问题：\n%v\n\n用户给出了以下回答：\n%s\n\n"+
				"请结合用户的回答，生成更新后的结构化 JSON 需求分析。questions 数组应为空，因为所有问题都已回答。",
			input.UserInput,
			extractPrevQuestions(input.StageData),
			answers,
		)
	}

	resp, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("clarify: resume LLM call failed: %w", err)
	}

	data, err := s.parseClarification(resp)
	if err != nil {
		return nil, fmt.Errorf("clarify: parse resumed response: %w", err)
	}

	data["questions"] = []string{}

	return &StageOutput{
		Result:              fmt.Sprintf("需求分析完成（含回答）: %v", data["user_story"]),
		Data:                data,
		Confidence:          0.95,
		RequiresHumanReview: false,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *ClarifyStage) renderPrompts(data map[string]any) (string, string, error) {
	if s.skill != nil {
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
	// Fallback without skill
	return s.buildSystemPrompt(data["FileTree"].(string)), s.buildInitialPrompt(data["UserInput"].(string)), nil
}

func truncateFileTree(fileTree string) string {
	if fileTree == "" {
		return ""
	}
	return TruncateString(fileTree, 4000)
}

// Fallback methods used when no skill is loaded.

func (s *ClarifyStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("你是一位资深的需求分析师。根据用户的自然语言描述，输出结构化的需求分析 JSON。\n\n")
	sb.WriteString("## 输出格式\n")
	sb.WriteString("请只返回一个 JSON 对象，放在 ```json``` 代码块中，包含以下字段：\n")
	sb.WriteString("- user_story: 字符串 — 简洁的用户故事，格式为「作为一个<角色>，我想要<功能>，以便<价值>」\n")
	sb.WriteString("- acceptance_criteria: 字符串数组 — 可验证的验收标准\n")
	sb.WriteString("- affected_areas: 字符串数组 — 涉及的模块/包/页面\n")
	sb.WriteString("- questions: 字符串数组 — 对模糊之处的澄清问题（如果需求已经清晰则为空数组）\n")
	sb.WriteString("- complexity: 字符串 — 取值为 \"trivial\"、\"simple\"、\"normal\"、\"complex\" 之一\n")
	sb.WriteString("  - trivial: 单行修改或配置调整\n")
	sb.WriteString("  - simple: 单个函数或小功能，无跨模块影响\n")
	sb.WriteString("  - normal: 子系统内多文件变更\n")
	sb.WriteString("  - complex: 跨模块变更、新增 API、数据库迁移\n\n")
	if fileTree != "" {
		sb.WriteString("## 项目文件结构\n")
		sb.WriteString("```\n")
		sb.WriteString(fileTree)
		sb.WriteString("\n```\n\n")
		sb.WriteString("请结合文件结构准确识别 affected_areas。\n")
	}
	return sb.String()
}

func (s *ClarifyStage) buildInitialPrompt(userInput string) string {
	return fmt.Sprintf("分析以下需求，输出结构化的 JSON 需求分析：\n\n%s", userInput)
}

func (s *ClarifyStage) parseClarification(raw string) (map[string]interface{}, error) {
	jsonStr := ExtractJSON(raw)
	if jsonStr == "" {
		return nil, fmt.Errorf("no JSON found in LLM response")
	}

	var parsed struct {
		UserStory          string   `json:"user_story"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		AffectedAreas      []string `json:"affected_areas"`
		Questions          []string `json:"questions"`
		Complexity         string   `json:"complexity"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	switch parsed.Complexity {
	case "trivial", "simple", "normal", "complex":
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
		"user_story":          parsed.UserStory,
		"acceptance_criteria": parsed.AcceptanceCriteria,
		"affected_areas":      parsed.AffectedAreas,
		"questions":           parsed.Questions,
		"complexity":          parsed.Complexity,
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
