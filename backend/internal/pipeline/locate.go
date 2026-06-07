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
	log.Printf("[Locate] ====== locate stage start ======")
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Extract sub-tasks from plan stage
	subTasks := ExtractSubTaskMaps(input.StageData)
	if len(subTasks) == 0 {
		return nil, fmt.Errorf("locate: no sub-tasks found in plan data")
	}

	log.Printf("[Locate] locating files for %d subtasks", len(subTasks))

	// Build workspace context (sandbox first, fallback to global)
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}

	// Build file tree context
	fileTree := ""
	if ws != nil {
		if ft, err := ws.FileTree(); err == nil {
			fileTree = ft
		}
	}

	// Read relevant file contents for context
	filePaths := ExtractStringSlice(input.StageData, "file_paths")
	fileContents := make(map[string]string)
	if ws != nil && len(filePaths) > 0 {
		fileContents = ReadOriginalFiles(ws, filePaths, 20480)
		log.Printf("[Locate] loaded %d candidate files", len(fileContents))
	}

	systemPrompt, prompt, err := s.renderPrompts(subTasks, fileTree, fileContents, input)
	if err != nil {
		log.Printf("[Locate] prompt render failed: %v", err)
		return nil, fmt.Errorf("locate: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Locate] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))
	log.Printf("[Locate] ====== calling LLM ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Locate] LLM call failed: %v", err)
		return nil, fmt.Errorf("locate: LLM call failed: %w", err)
	}

	log.Printf("[Locate] LLM response received: len=%d", len(resp))

	locations, err := s.parseLocations(resp)
	if err != nil {
		return nil, fmt.Errorf("locate: parse response: %w", err)
	}
	allFiles := s.collectFiles(locations)
	if len(allFiles) == 0 {
		return nil, fmt.Errorf("locate: no concrete file paths produced")
	}
	locationMaps := s.locationsToMaps(locations)

	log.Printf("[Locate] ====== locate stage complete: locations=%d, files=%d ======", len(locations), len(allFiles))

	data := map[string]interface{}{"locations": locationMaps, "file_paths": allFiles}
	data = AttachModelMetrics(data, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("Located %d modifications across %d files", len(locations), len(allFiles)),
		Data:                data,
		Confidence:          0.85,
		RequiresHumanReview: false,
	}, nil
}

// locateEntryFlexible uses json.RawMessage for task_id so that both
// string ("T1") and numeric (1) values from the LLM are accepted.
type locateEntryFlexible struct {
	TaskID     json.RawMessage `json:"task_id"`
	TaskTitle  string          `json:"task_title"`
	FilePath   string          `json:"file_path"`
	ChangeType string          `json:"change_type"` // "modify" or "add"
	TargetFunc string          `json:"target_function"`
	Reason     string          `json:"reason"`
}

type locateEntry struct {
	TaskID     string
	TaskTitle  string
	FilePath   string
	ChangeType string
	TargetFunc string
	Reason     string
}

// flexToEntry converts a flexible entry (with raw task_id) into a locateEntry
// by accepting both string and numeric task_id values.
func flexToEntry(f locateEntryFlexible) locateEntry {
	var taskIDStr string
	trimmed := strings.TrimSpace(string(f.TaskID))
	if len(trimmed) == 0 {
		taskIDStr = ""
	} else if trimmed[0] == '"' {
		// Already a JSON string like "T1"
		_ = json.Unmarshal(f.TaskID, &taskIDStr)
	} else {
		// Numeric like 1 or 1.0
		taskIDStr = trimmed
	}
	return locateEntry{
		TaskID:     taskIDStr,
		TaskTitle:  f.TaskTitle,
		FilePath:   f.FilePath,
		ChangeType: f.ChangeType,
		TargetFunc: f.TargetFunc,
		Reason:     f.Reason,
	}
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *LocateStage) renderPrompts(subTasks []map[string]interface{}, fileTree string, fileContents map[string]string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"SubTasks":          subTasks,
			"FileTree":          truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
			"FileContents":      fileContents,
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
		sb.WriteString(TruncateString(fileTree, s.cfg.Context.FileTreeMax))
		sb.WriteString("\n```\n\n")
	}

	if len(fileContents) > 0 {
		sb.WriteString("## Relevant File Contents\n")
		for path, content := range fileContents {
			sb.WriteString(fmt.Sprintf("### %s\n```\n%s\n```\n\n", path, TruncateString(content, s.cfg.Context.ContentMax)))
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
	return ExtractSubTaskMaps(data)
}

func (s *LocateStage) parseLocations(raw string) ([]locateEntry, error) {
	jsonStr := ExtractJSON(raw)

	log.Printf("[Locate] raw response preview: %s", TruncateString(raw, 500))
	log.Printf("[Locate] extracted JSON preview: %s", TruncateString(jsonStr, 500))

	// First pass: parse with flexible task_id type (accepts both string and number).
	var parsed struct {
		Locations []locateEntryFlexible `json:"locations"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		log.Printf("[Locate] JSON parse failed for object wrapper: %v", err)
		// Try as direct array
		var entries []locateEntryFlexible
		if err2 := json.Unmarshal([]byte(jsonStr), &entries); err2 == nil {
			result := make([]locateEntry, len(entries))
			for i, e := range entries {
				result[i] = flexToEntry(e)
			}
			log.Printf("[Locate] parsed direct array with %d entries", len(result))
			return result, nil
		}
		log.Printf("[Locate] JSON parse failed: %v", err)
		return nil, err
	}

	result := make([]locateEntry, len(parsed.Locations))
	for i, f := range parsed.Locations {
		result[i] = flexToEntry(f)
	}
	log.Printf("[Locate] parsed %d location entries", len(result))
	for i, e := range result {
		log.Printf("[Locate]   [%d] task_id=%s file=%s change=%s", i, e.TaskID, e.FilePath, e.ChangeType)
	}
	return result, nil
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
