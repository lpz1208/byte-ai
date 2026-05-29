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

// LocateStage identifies the exact files and functions that need modification
// based on the technical plan and sub-tasks.
type LocateStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewLocateStage constructs a LocateStage.
func NewLocateStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *LocateStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("locate")
	return &LocateStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
}

func (s *LocateStage) Name() string    { return "locate" }
func (s *LocateStage) Type() StageType { return StageTypeLocate }
func (s *LocateStage) HumanIntervention() *InterventionPoint {
	return nil // location is automatic
}

// Process executes the locate stage.
func (s *LocateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Locate] ====== 文件定位阶段开始 ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Extract sub-tasks from plan stage
	subTasks := s.extractSubTasks(input.StageData)
	if len(subTasks) == 0 {
		log.Printf("[Locate] 未找到子任务，跳过")
		return &StageOutput{
			Result:     "No sub-tasks found in plan data",
			Data:       make(map[string]interface{}),
			Confidence: 0.5,
		}, nil
	}

	log.Printf("[Locate] 找到 %d 个子任务", len(subTasks))

	// Build file tree context
	fileTree := ""
	if s.ws != nil {
		if ft, err := s.ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	// Read relevant file contents for context
	filePaths := extractStringSliceFromData(input.StageData, "file_paths")
	fileContents := make(map[string]string)
	if s.ws != nil && len(filePaths) > 0 {
		fileContents = ReadOriginalFiles(s.ws, filePaths, 20480)
		log.Printf("[Locate] 读取了 %d 个文件内容", len(fileContents))
	}

	systemPrompt, prompt, err := s.renderPrompts(subTasks, fileTree, fileContents)
	if err != nil {
		log.Printf("[Locate] 渲染提示词失败: %v", err)
		return nil, fmt.Errorf("locate: render prompts: %w", err)
	}

	log.Printf("[Locate] 提示词准备完成: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Locate] ====== 开始调用 LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Locate] LLM 调用失败: %v", err)
		return nil, fmt.Errorf("locate: LLM call failed: %w", err)
	}

	log.Printf("[Locate] LLM 响应收到: len=%d", len(resp))

	locations := s.parseLocations(resp)
	allFiles := s.collectFiles(locations)
	locationMaps := s.locationsToMaps(locations)

	log.Printf("[Locate] ====== 文件定位阶段完成: %d 处修改, %d 个文件 ======", len(locations), len(allFiles))

	return &StageOutput{
		Result:              fmt.Sprintf("Located %d modifications across %d files", len(locations), len(allFiles)),
		Data:                map[string]interface{}{"locations": locationMaps, "file_paths": allFiles},
		Confidence:          0.85,
		RequiresHumanReview: false,
	}, nil
}

type locateEntry struct {
	TaskID       string `json:"task_id"`
	TaskTitle    string `json:"task_title"`
	FilePath     string `json:"file_path"`
	ChangeType   string `json:"change_type"` // "modify" or "add"
	TargetFunc   string `json:"target_function"`
	Reason       string `json:"reason"`
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *LocateStage) renderPrompts(subTasks []map[string]interface{}, fileTree string, fileContents map[string]string) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"SubTasks":     subTasks,
			"FileTree":     truncateFileTree(fileTree),
			"FileContents": fileContents,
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
	return s.buildSystemPrompt(fileTree, fileContents), s.buildPrompt(subTasks), nil
}

func (s *LocateStage) buildSystemPrompt(fileTree string, fileContents map[string]string) string {
	var sb strings.Builder
	sb.WriteString("You are a senior developer who knows this codebase intimately. Given sub-tasks from a technical plan, locate the exact files and functions that need to be modified.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return a JSON object inside ```json``` with a single key \"locations\", an array of objects:\n")
	sb.WriteString("Each object: {task_id, task_title, file_path, change_type: \"modify\"|\"add\", target_function, reason}\n\n")

	if fileTree != "" {
		sb.WriteString("## Project Files\n```\n")
		sb.WriteString(TruncateString(fileTree, 6000))
		sb.WriteString("\n```\n\n")
	}

	if len(fileContents) > 0 {
		sb.WriteString("## Relevant File Contents\n")
		for path, content := range fileContents {
			sb.WriteString(fmt.Sprintf("### %s\n```\n%s\n```\n\n", path, TruncateString(content, 3000)))
		}
	}

	sb.WriteString("Use REAL file paths from the project structure above. If a sub-task requires a new file, set change_type to \"add\".\n")
	return sb.String()
}

func (s *LocateStage) buildPrompt(subTasks []map[string]interface{}) string {
	var sb strings.Builder
	sb.WriteString("Locate the files and functions for these sub-tasks:\n\n")
	for i, task := range subTasks {
		id := fmt.Sprintf("task_%d", i+1)
		if v, ok := task["id"].(string); ok && v != "" {
			id = v
		}
		title := "unknown"
		if v, ok := task["title"].(string); ok {
			title = v
		}
		desc := ""
		if v, ok := task["description"].(string); ok {
			desc = v
		}
		sb.WriteString(fmt.Sprintf("### %s: %s\n%s\n\n", id, title, desc))

		if paths, ok := task["file_paths"].([]string); ok && len(paths) > 0 {
			sb.WriteString("Suggested paths: " + strings.Join(paths, ", ") + "\n\n")
		} else if pathsRaw, ok := task["file_paths"].([]interface{}); ok {
			var paths []string
			for _, p := range pathsRaw {
				if ps, ok := p.(string); ok {
					paths = append(paths, ps)
				}
			}
			if len(paths) > 0 {
				sb.WriteString("Suggested paths: " + strings.Join(paths, ", ") + "\n\n")
			}
		}
	}
	return sb.String()
}

func (s *LocateStage) extractSubTasks(data map[string]interface{}) []map[string]interface{} {
	raw := extractSubTasksFromData(data)
	var tasks []map[string]interface{}
	for _, t := range raw {
		if m, ok := t.(map[string]interface{}); ok {
			tasks = append(tasks, m)
		}
	}
	return tasks
}

func (s *LocateStage) parseLocations(raw string) []locateEntry {
	jsonStr := ExtractJSON(raw)

	var parsed struct {
		Locations []locateEntry `json:"locations"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		// Try as direct array
		var entries []locateEntry
		if err2 := json.Unmarshal([]byte(jsonStr), &entries); err2 == nil {
			return entries
		}
		return nil
	}
	return parsed.Locations
}

func (s *LocateStage) collectFiles(locations []locateEntry) []string {
	seen := make(map[string]bool)
	var files []string
	for _, loc := range locations {
		if loc.FilePath != "" && !seen[loc.FilePath] {
			seen[loc.FilePath] = true
			files = append(files, loc.FilePath)
		}
	}
	return files
}

func (s *LocateStage) locationsToMaps(entries []locateEntry) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(entries))
	for _, e := range entries {
		result = append(result, map[string]interface{}{
			"task_id":         e.TaskID,
			"task_title":      e.TaskTitle,
			"file_path":       e.FilePath,
			"change_type":     e.ChangeType,
			"target_function": e.TargetFunc,
			"reason":          e.Reason,
		})
	}
	return result
}

func extractSubTasksFromData(data map[string]interface{}) []interface{} {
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
