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

func init() {
	RegisterStage("locate", func(deps StageDeps) Stage {
		return NewLocateStage(deps.LLM, deps.WS, deps.Cfg, deps.Skill)
	})
}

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
	constraints := mergeConstraints(ExtractStringSlice(input.StageData, "constraints"), inferHardConstraints(input.UserInput, ExtractString(input.StageData, "user_story"), strings.Join(ExtractStringSlice(input.StageData, "acceptance_criteria"), "\n")))
	subTasks = filterSubTasksByConstraints(subTasks, constraints)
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
	filePaths = filterPathsByConstraints(filePaths, constraints)
	fileContents := make(map[string]string)
	if ws != nil && len(filePaths) > 0 {
		fileContents = ReadOriginalFiles(ws, filePaths, 20480)
		log.Printf("[Locate] loaded %d candidate files", len(fileContents))
	}

	systemPrompt, prompt, err := s.renderPrompts(subTasks, fileTree, fileContents, constraints, input)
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
	locations = filterLocationsByConstraints(locations, constraints)
	allFiles := s.collectFiles(locations)
	if len(allFiles) == 0 {
		return nil, fmt.Errorf("locate: no concrete file paths produced")
	}
	locationMaps := s.locationsToMaps(locations)

	log.Printf("[Locate] ====== locate stage complete: locations=%d, files=%d ======", len(locations), len(allFiles))

	data := map[string]interface{}{"locations": locationMaps, "file_paths": allFiles, "constraints": constraints}
	data = AttachModelMetrics(data, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("已定位 %d 处修改，涉及 %d 个文件", len(locations), len(allFiles)),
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
func (s *LocateStage) renderPrompts(subTasks []map[string]interface{}, fileTree string, fileContents map[string]string, constraints []string, input *StageInput) (string, string, error) {
	if s.skill == nil {
		return "", "", fmt.Errorf("locate stage requires skill YAML (no hardcoded fallback)")
	}
	data := map[string]any{
		"SubTasks":          subTasks,
		"FileTree":          truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
		"FileContents":      fileContents,
		"Constraints":       constraints,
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

func filterLocationsByConstraints(locations []locateEntry, constraints []string) []locateEntry {
	if len(locations) == 0 || len(constraints) == 0 {
		return locations
	}
	out := make([]locateEntry, 0, len(locations))
	for _, loc := range locations {
		if pathAllowedByConstraints(loc.FilePath, constraints) {
			out = append(out, loc)
		}
	}
	return out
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
