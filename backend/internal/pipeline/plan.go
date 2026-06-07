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
	log.Printf("[Plan] ====== plan stage start ======")
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Extract requirement and design from stage data
	requirement := ExtractString(input.StageData, "user_story")
	designDesc := ExtractString(input.StageData, "description")
	edgeCases := ExtractStringSlice(input.StageData, "edge_cases")

	log.Printf("[Plan] requirement: %s", TruncateString(requirement, s.cfg.Context.LogPreviewMax))
	log.Printf("[Plan] design description: %s", TruncateString(designDesc, s.cfg.Context.LogPreviewMax))
	log.Printf("[Plan] edge cases: %d", len(edgeCases))

	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	systemPrompt, prompt, err := s.renderPrompts(requirement, designDesc, edgeCases, fileTree, input)
	if err != nil {
		log.Printf("[Plan] render prompts failed: %v", err)
		return nil, fmt.Errorf("plan: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Plan] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Plan] ====== calling LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Plan] LLM call failed: %v", err)
		return nil, fmt.Errorf("plan: LLM call failed: %w", err)
	}

	log.Printf("[Plan] LLM response received: len=%d", len(resp))

	data, err := s.parsePlanOutput(resp)
	if err != nil {
		log.Printf("[Plan] parse response failed, falling back to a minimal plan: %v", err)
		data = s.fallbackPlanData(input, resp, nil)
	}
	data = s.ensureConcretePlan(data, input, resp)
	data = AttachModelMetrics(data, s.einoModel)
	subTasks := ExtractSubTaskMaps(data)
	if len(subTasks) == 0 {
		return nil, fmt.Errorf("plan: no sub_tasks produced; refusing to continue without a concrete implementation plan")
	}

	log.Printf("[Plan] ====== plan stage complete: %d sub-tasks ======", len(subTasks))

	return &StageOutput{
		Result:              fmt.Sprintf("Technical plan with %d sub-tasks generated", len(subTasks)),
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: false,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *PlanStage) renderPrompts(requirement, design string, edgeCases []string, fileTree string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Requirement":       requirement,
			"Design":            design,
			"EdgeCases":         edgeCases,
			"FileTree":          truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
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
	sb.WriteString("\n## sub_tasks Quality Rules\n")
	sb.WriteString("Each sub_task MUST be small, concrete, and actionable:\n")
	sb.WriteString("- id: use string format like T1, T2, T3 (NOT numbers)\n")
	sb.WriteString("- file_paths: list ONLY real files that need to be created or modified (1-3 files per task)\n")
	sb.WriteString("- description: specific enough that a developer knows exactly what to change in each file\n")
	sb.WriteString("- Split work into 3-7 sub_tasks. Avoid vague tasks like implement the feature.\n")
	sb.WriteString("- Prefer small targeted changes over large rewrites.\n\n")
	sb.WriteString("- dependencies: array of strings - external packages needed\n\n")
	if fileTree != "" {
		sb.WriteString("## Project Structure\n```\n")
		sb.WriteString(TruncateString(fileTree, s.cfg.Context.FileTreeMax))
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

func (s *PlanStage) parsePlanOutput(raw string) (map[string]interface{}, error) {
	jsonStr := ExtractJSON(raw)

	var parsed struct {
		DataModel          []interface{} `json:"data_model"`
		APIEndpoints       []interface{} `json:"api_endpoints"`
		FrontendComponents []interface{} `json:"frontend_components"`
		SubTasks           []struct {
			ID          interface{} `json:"id"`
			Title       string      `json:"title"`
			FilePaths   []string    `json:"file_paths"`
			Difficulty  string      `json:"difficulty"`
			Description string      `json:"description"`
		} `json:"sub_tasks"`
		Dependencies []string `json:"dependencies"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		return map[string]interface{}{
			"raw_plan":            raw,
			"data_model":          []interface{}{},
			"api_endpoints":       []interface{}{},
			"frontend_components": []interface{}{},
			"sub_tasks":           []interface{}{},
			"dependencies":        []string{},
		}, err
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
			"id":          normalizeTaskID(st.ID),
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
	}, nil
}

func (s *PlanStage) ensureConcretePlan(data map[string]interface{}, input *StageInput, raw string) map[string]interface{} {
	if len(ExtractSubTaskMaps(data)) > 0 {
		return data
	}
	log.Printf("[Plan] no sub_tasks produced, falling back to a minimal plan")
	return s.fallbackPlanData(input, raw, data)
}

func (s *PlanStage) fallbackPlanData(input *StageInput, raw string, existing map[string]interface{}) map[string]interface{} {
	data := make(map[string]interface{})
	for k, v := range existing {
		data[k] = v
	}
	if _, ok := data["data_model"]; !ok {
		data["data_model"] = []interface{}{}
	}
	if _, ok := data["api_endpoints"]; !ok {
		data["api_endpoints"] = []interface{}{}
	}
	if _, ok := data["frontend_components"]; !ok {
		data["frontend_components"] = []interface{}{}
	}
	if _, ok := data["dependencies"]; !ok {
		data["dependencies"] = []string{}
	}

	requirement := ExtractString(input.StageData, "user_story")
	if strings.TrimSpace(requirement) == "" {
		requirement = input.UserInput
	}
	if strings.TrimSpace(requirement) == "" {
		requirement = "Implement the requested change"
	}
	description := ExtractString(input.StageData, "description")
	if strings.TrimSpace(description) == "" {
		description = requirement
	}

	filePaths := ExtractStringSlice(input.StageData, "file_paths")
	data["sub_tasks"] = []interface{}{
		map[string]interface{}{
			"id":          "1",
			"title":       TruncateString(requirement, 80),
			"file_paths":  filePaths,
			"difficulty":  "medium",
			"description": description,
		},
	}
	data["file_paths"] = uniqueStrings(filePaths)
	data["raw_plan"] = raw
	data["fallback_plan"] = true
	return data
}

func normalizeTaskID(id interface{}) string {
	switch v := id.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return fmt.Sprintf("%.0f", v)
	case int:
		return fmt.Sprintf("%d", v)
	case int64:
		return fmt.Sprintf("%d", v)
	case json.Number:
		return v.String()
	default:
		if v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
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
