package pipeline

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

// GenerateStage calls the LLM to produce code in <<<FILE: path>>>...<<<ENDFILE>>> format.
// It supports full-file mode and diff mode, injects coding style DNA and fix-loop context.
type GenerateStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewGenerateStage constructs a GenerateStage.
func NewGenerateStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *GenerateStage {
	return &GenerateStage{llm: c, ws: ws, cfg: cfg}
}

func (s *GenerateStage) Name() string    { return "generate" }
func (s *GenerateStage) Type() StageType { return StageTypeGenerate }
func (s *GenerateStage) HumanIntervention() *InterventionPoint {
	return &InterventionPoint{
		StageName: "generate",
		Type:      InterventionApprove,
		Message:   "Review the generated code before it is written to disk.",
	}
}

// Process executes the code generation stage.
func (s *GenerateStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Collect all context from previous stages
	requirement := extractStringFromData(input.StageData, "user_story")
	design := extractStringFromData(input.StageData, "description")
	subTasks := extractSubTasksForGenerate(input.StageData)
	locations := extractLocationsForGenerate(input.StageData)

	// Read original files that will be modified
	filePaths := extractStringSliceFromData(input.StageData, "file_paths")
	originalFiles := make(map[string]string)
	if s.ws != nil && len(filePaths) > 0 {
		originalFiles = ReadOriginalFiles(s.ws, filePaths, 20480) // 20KB max
	}

	// Build system prompt with style DNA, preferences, and fix loop context
	systemPrompt := s.buildSystemPrompt(originalFiles, input)
	prompt := s.buildPrompt(requirement, design, subTasks, locations, originalFiles)

	resp, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return nil, fmt.Errorf("generate: LLM call failed: %w", err)
	}

	// Parse generated files from the response
	generatedFiles := s.extractGeneratedFiles(resp)
	if len(generatedFiles) == 0 {
		// Try alternate format: fenced code blocks with file paths
		generatedFiles = s.extractFencedFiles(resp)
	}

	var modifiedPaths []string
	for path := range generatedFiles {
		modifiedPaths = append(modifiedPaths, path)
	}

	return &StageOutput{
		Result:              fmt.Sprintf("Generated %d files", len(generatedFiles)),
		Data: map[string]interface{}{
			"generated_files": generatedFiles,
			"raw_output":      TruncateString(resp, 5000),
		},
		Confidence:          0.75,
		RequiresHumanReview: true,
		FilesModified:       modifiedPaths,
	}, nil
}

func (s *GenerateStage) buildSystemPrompt(originalFiles map[string]string, input *StageInput) string {
	var sb strings.Builder

	sb.WriteString("You are an expert software developer. Generate complete, production-quality code.\n\n")

	// Style DNA injection
	if styleDNA := s.extractStyleDNA(); styleDNA != "" {
		sb.WriteString("## Project Coding Style\n")
		sb.WriteString(styleDNA)
		sb.WriteString("\n\n")
	}

	// Preference rules injection
	if prefs := s.loadPreferences(); prefs != "" {
		sb.WriteString("## Historical Preferences\n")
		sb.WriteString("Apply these preferences when writing code:\n")
		sb.WriteString(prefs)
		sb.WriteString("\n\n")
	}

	// Fix loop context
	if fixPrompt := s.buildFixLoopPrompt(input.StageData); fixPrompt != "" {
		sb.WriteString("## Fix Loop Context\n")
		sb.WriteString(fixPrompt)
		sb.WriteString("\n\n")
	}

	sb.WriteString("## Output Format\n")
	sb.WriteString("For each file, use EXACTLY this format:\n")
	sb.WriteString("<<<FILE: path/to/file.ext>>>\n")
	sb.WriteString("// complete file content here\n")
	sb.WriteString("<<<ENDFILE>>>\n\n")
	sb.WriteString("Important rules:\n")
	sb.WriteString("- Write COMPLETE file contents, not partial snippets\n")
	sb.WriteString("- Use real file paths from the project\n")
	sb.WriteString("- Include all necessary imports\n")
	sb.WriteString("- Follow the project's existing coding style\n")

	return sb.String()
}

func (s *GenerateStage) buildPrompt(requirement, design string, subTasks []interface{}, locations []interface{}, originalFiles map[string]string) string {
	var sb strings.Builder

	sb.WriteString("### Requirement\n")
	sb.WriteString(requirement)
	sb.WriteString("\n\n")

	if design != "" {
		sb.WriteString("### Design\n")
		sb.WriteString(design)
		sb.WriteString("\n\n")
	}

	if len(subTasks) > 0 {
		sb.WriteString("### Sub-tasks\n")
		for i, t := range subTasks {
			if m, ok := t.(map[string]interface{}); ok {
				title := extractStringFromMap(m, "title")
				desc := extractStringFromMap(m, "description")
				difficulty := extractStringFromMap(m, "difficulty")
				sb.WriteString(fmt.Sprintf("%d. [%s] %s: %s\n", i+1, difficulty, title, desc))
			}
		}
		sb.WriteString("\n")
	}

	if len(locations) > 0 {
		sb.WriteString("### File Locations\n")
		sb.WriteString("| Task | File | Change Type | Target Function |\n")
		sb.WriteString("|------|------|-------------|-----------------|\n")
		for _, l := range locations {
			if m, ok := l.(map[string]interface{}); ok {
				taskTitle := extractStringFromMap(m, "task_title")
				filePath := extractStringFromMap(m, "file_path")
				changeType := extractStringFromMap(m, "change_type")
				targetFunc := extractStringFromMap(m, "target_function")
				sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", taskTitle, filePath, changeType, targetFunc))
			}
		}
		sb.WriteString("\n")
	}

	if len(originalFiles) > 0 {
		sb.WriteString("### Original File Contents (for reference)\n")
		for path, content := range originalFiles {
			sb.WriteString(fmt.Sprintf("#### %s\n```\n%s\n```\n\n", path, TruncateString(content, 4000)))
		}
	}

	sb.WriteString("Generate the complete files now.\n")
	return sb.String()
}

// extractGeneratedFiles parses <<<FILE: path>>>...<<<ENDFILE>>> format.
func (s *GenerateStage) extractGeneratedFiles(text string) map[string]string {
	result := make(map[string]string)
	re := regexp.MustCompile("(?s)<<<FILE:\\s*(.*?)>>>\\s*\\n(.*?)<<<ENDFILE>>>")
	matches := re.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		path := strings.TrimSpace(m[1])
		content := m[2]
		// Trim leading/trailing blank lines
		content = strings.TrimPrefix(content, "\n")
		content = strings.TrimSuffix(content, "\n")
		result[path] = content
	}
	return result
}

// extractFencedFiles tries to extract files from code blocks with path headers.
func (s *GenerateStage) extractFencedFiles(text string) map[string]string {
	result := make(map[string]string)
	// Match: ```path\n...code...\n```
	re := regexp.MustCompile("(?m)^```([\\w./_-]+\\.[\\w]+)\\s*\\n((?:.*\\n)*?)```")
	matches := re.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		path := strings.TrimSpace(m[1])
		content := m[2]
		if isLanguageID(path) {
			continue
		}
		result[path] = strings.TrimSuffix(content, "\n")
	}
	return result
}

func isLanguageID(s string) bool {
	langIDs := map[string]bool{
		"go": true, "json": true, "yaml": true, "bash": true, "sh": true,
		"sql": true, "diff": true, "toml": true, "python": true, "java": true,
		"javascript": true, "typescript": true, "rust": true, "html": true, "css": true,
		"xml": true, "protobuf": true, "dockerfile": true, "makefile": true,
	}
	return langIDs[strings.ToLower(s)]
}

func (s *GenerateStage) extractStyleDNA() string {
	if s.ws == nil || s.cfg == nil || !s.cfg.Style.Enabled {
		return ""
	}
	// Read a few Go files to extract coding style patterns
	extensions := []string{".go"}
	style, err := s.ws.ReadFilesForContext(extensions, 8192)
	if err != nil || style == "" {
		return ""
	}
	return TruncateString(style, 4000)
}

func (s *GenerateStage) loadPreferences() string {
	if s.ws == nil || s.cfg == nil || !s.cfg.Preference.Enabled {
		return ""
	}
	prefPath := ".super-individual/preferences.md"
	result, err := s.ws.ReadFile(prefPath)
	if err != nil {
		return ""
	}
	return result.Content
}

func (s *GenerateStage) buildFixLoopPrompt(data map[string]interface{}) string {
	if data == nil {
		return ""
	}
	raw, ok := data["fix_loop_state"]
	if !ok {
		return ""
	}

	// Try to extract fix loop state fields from the data map
	if fls, ok := raw.(*FixLoopState); ok && fls.CurrentIteration > 0 {
		return fls.BuildFixPrompt()
	}

	// Try as a generic map
	if m, ok := raw.(map[string]interface{}); ok {
		iter, _ := m["current_iteration"].(float64)
		if iter > 0 {
			maxIter, _ := m["max_iterations"].(float64)
			lastErr, _ := m["last_error"].(string)
			lastFix, _ := m["last_fix"].(string)
			return fmt.Sprintf("This is fix attempt %d of %d.\nPrevious error:\n%s\nPrevious fix applied:\n%s\n",
				int(iter), int(maxIter), lastErr, lastFix)
		}
	}
	return ""
}

func extractSubTasksForGenerate(data map[string]interface{}) []interface{} {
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

func extractLocationsForGenerate(data map[string]interface{}) []interface{} {
	if data == nil {
		return nil
	}
	raw, ok := data["locations"]
	if !ok {
		return nil
	}
	locs, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	return locs
}

func extractStringFromMap(m map[string]interface{}, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return fmt.Sprintf("%v", v)
	}
	return s
}
