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

// PlanStage creates a technical implementation plan from the design blueprint.
type PlanStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewPlanStage constructs a PlanStage.
func NewPlanStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *PlanStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("plan")
	return &PlanStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
}

func (s *PlanStage) Name() string    { return "plan" }
func (s *PlanStage) Type() StageType { return StageTypePlan }
func (s *PlanStage) HumanIntervention() *InterventionPoint {
	return nil // planning is automatic
}

// Process executes the planning stage.
func (s *PlanStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Plan] ====== 技术规划阶段开始 ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Extract requirement and design from stage data
	requirement := extractStringFromData(input.StageData, "user_story")
	designDesc := extractStringFromData(input.StageData, "description")
	edgeCases := extractStringSliceFromData(input.StageData, "edge_cases")

	log.Printf("[Plan] 需求: %s", truncateLogStr(requirement, 150))
	log.Printf("[Plan] 设计描述: %s", truncateLogStr(designDesc, 150))
	log.Printf("[Plan] 边界情况: %d 项", len(edgeCases))

	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	systemPrompt, prompt, err := s.renderPrompts(requirement, designDesc, edgeCases, fileTree)
	if err != nil {
		log.Printf("[Plan] 渲染提示词失败: %v", err)
		return nil, fmt.Errorf("plan: render prompts: %w", err)
	}

	log.Printf("[Plan] 提示词准备完成: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Plan] ====== 开始调用 LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Plan] LLM 调用失败: %v", err)
		return nil, fmt.Errorf("plan: LLM call failed: %w", err)
	}

	log.Printf("[Plan] LLM 响应收到: len=%d", len(resp))

	data := s.parsePlanOutput(resp)
	subTasks := extractSubTasks(data)

	log.Printf("[Plan] ====== 技术规划阶段完成: %d 子任务 ======", len(subTasks))

	return &StageOutput{
		Result:              fmt.Sprintf("Technical plan with %d sub-tasks generated", len(subTasks)),
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: false,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *PlanStage) renderPrompts(requirement, design string, edgeCases []string, fileTree string) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Requirement": requirement,
			"Design":      design,
			"EdgeCases":   edgeCases,
			"FileTree":    truncateFileTree(fileTree),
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
	return s.buildSystemPrompt(fileTree), s.buildPrompt(requirement, design, edgeCases), nil
}

func (s *PlanStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("You are a senior software architect. Create a detailed technical implementation plan.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return a JSON object inside ```json``` with:\n")
	sb.WriteString("- data_model: array of objects with {entity, changes: [{field, type, description}]}\n")
	sb.WriteString("- api_endpoints: array of objects with {method, path, description, request_body, response}\n")
	sb.WriteString("- frontend_components: array of objects with {component, file_path, description}\n")
	sb.WriteString("- sub_tasks: array of objects with {id, title, file_paths: [string], difficulty: \"easy\"|\"medium\"|\"hard\", description}\n")
	sb.WriteString("- dependencies: array of strings — external packages needed\n\n")
	if fileTree != "" {
		sb.WriteString("## Project Structure\n```\n")
		sb.WriteString(TruncateString(fileTree, 4000))
		sb.WriteString("\n```\n")
		sb.WriteString("Use real file paths from the project structure above.\n")
	}
	return sb.String()
}

func (s *PlanStage) buildPrompt(requirement, design string, edgeCases []string) string {
	var sb strings.Builder
	sb.WriteString("Create a technical implementation plan:\n\n")
	sb.WriteString(fmt.Sprintf("### Requirement\n%s\n\n", requirement))
	if design != "" {
		sb.WriteString(fmt.Sprintf("### Design\n%s\n\n", design))
	}
	if len(edgeCases) > 0 {
		sb.WriteString("### Edge Cases to Handle\n")
		for _, ec := range edgeCases {
			sb.WriteString(fmt.Sprintf("- %s\n", ec))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func (s *PlanStage) parsePlanOutput(raw string) map[string]interface{} {
	jsonStr := ExtractJSON(raw)

	var parsed struct {
		DataModel         []interface{} `json:"data_model"`
		APIEndpoints      []interface{} `json:"api_endpoints"`
		FrontendComponents []interface{} `json:"frontend_components"`
		SubTasks          []struct {
			ID          string   `json:"id"`
			Title       string   `json:"title"`
			FilePaths   []string `json:"file_paths"`
			Difficulty  string   `json:"difficulty"`
			Description string   `json:"description"`
		} `json:"sub_tasks"`
		Dependencies []string `json:"dependencies"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		// Fallback
		return map[string]interface{}{
			"raw_plan":            raw,
			"data_model":          []interface{}{},
			"api_endpoints":       []interface{}{},
			"frontend_components": []interface{}{},
			"sub_tasks":           []interface{}{},
			"dependencies":        []string{},
		}
	}

	// Ensure non-nil slices
	if parsed.DataModel == nil {
		parsed.DataModel = []interface{}{}
	}
	if parsed.APIEndpoints == nil {
		parsed.APIEndpoints = []interface{}{}
	}
	if parsed.FrontendComponents == nil {
		parsed.FrontendComponents = []interface{}{}
	}
	if parsed.Dependencies == nil {
		parsed.Dependencies = []string{}
	}

	// Convert sub_tasks to interface slice
	subTasks := make([]interface{}, 0, len(parsed.SubTasks))
	allFilePaths := make([]string, 0)
	for _, st := range parsed.SubTasks {
		if st.FilePaths == nil {
			st.FilePaths = []string{}
		}
		subTasks = append(subTasks, map[string]interface{}{
			"id":          st.ID,
			"title":       st.Title,
			"file_paths":  st.FilePaths,
			"difficulty":  st.Difficulty,
			"description": st.Description,
		})
		allFilePaths = append(allFilePaths, st.FilePaths...)
	}

	return map[string]interface{}{
		"data_model":          parsed.DataModel,
		"api_endpoints":       parsed.APIEndpoints,
		"frontend_components": parsed.FrontendComponents,
		"sub_tasks":           subTasks,
		"dependencies":        parsed.Dependencies,
		"file_paths":          uniqueStrings(allFilePaths),
	}
}

func extractSubTasks(data map[string]interface{}) []interface{} {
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

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// extractStringFromData safely extracts a string from a map.
func extractStringFromData(data map[string]interface{}, key string) string {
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

// extractStringSliceFromData safely extracts a []string from a map.
func extractStringSliceFromData(data map[string]interface{}, key string) []string {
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
