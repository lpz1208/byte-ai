package pipeline

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	eino_tool "github.com/super-individual/backend/internal/eino/tool"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

func init() {
	RegisterStage("generate", func(deps StageDeps) Stage {
		return NewGenerateStage(deps.LLM, deps.WS, deps.Cfg, deps.Skill)
	})
}

// GenerateStage calls the LLM to produce code in <<<FILE: path>>>...<<<ENDFILE>>> format.
// It supports full-file mode and diff mode, injects coding style DNA and fix-loop context.
type GenerateStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewGenerateStage constructs a GenerateStage.
func NewGenerateStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *GenerateStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("generate")
	return &GenerateStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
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
	log.Printf("[Generate] ====== generate stage start ======")
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Collect all context from previous stages
	requirement := ExtractString(input.StageData, "user_story")
	design := ExtractString(input.StageData, "description")
	constraints := mergeConstraints(ExtractStringSlice(input.StageData, "constraints"), inferHardConstraints(input.UserInput, requirement, strings.Join(ExtractStringSlice(input.StageData, "acceptance_criteria"), "\n")))
	if input.StageData != nil {
		input.StageData["constraints"] = constraints
	}
	subTasksRaw := ExtractSubTaskMaps(input.StageData)
	subTasksRaw = filterSubTasksByConstraints(subTasksRaw, constraints)
	subTasks := make([]interface{}, len(subTasksRaw))
	for i, t := range subTasksRaw {
		subTasks[i] = t
	}
	locations := filterLocationMapsForGenerate(extractLocationsForGenerate(input.StageData), constraints)

	log.Printf("[Generate] requirement: %s", TruncateString(requirement, s.cfg.Context.LogPreviewMax))
	log.Printf("[Generate] subtasks=%d, locations=%d", len(subTasks), len(locations))

	// Read original files that will be modified
	filePaths := ExtractStringSlice(input.StageData, "file_paths")
	filePaths = filterPathsByConstraints(filePaths, constraints)
	if len(filePaths) == 0 {
		return nil, fmt.Errorf("generate: no located file paths; run locate before generating code")
	}
	originalFiles := make(map[string]string)
	readWS := input.Workspace
	if readWS == nil {
		readWS = s.ws
	}
	if readWS != nil && len(filePaths) > 0 {
		originalFiles = ReadOriginalFiles(readWS, filePaths, 20480) // 20KB max
		log.Printf("[Generate] loaded %d original files", len(originalFiles))
	}

	if generatedFiles, replacements := s.tryExactReplacement(input.UserInput, requirement, filePaths, originalFiles); len(generatedFiles) > 0 {
		var modifiedPaths []string
		for path := range generatedFiles {
			modifiedPaths = append(modifiedPaths, path)
		}
		log.Printf("[Generate] exact replacement succeeded without LLM: files=%d, replacements=%d", len(generatedFiles), replacements)
		data := AttachModelMetrics(map[string]interface{}{
			"generated_files":   generatedFiles,
			"edit_type":         "exact_replacement",
			"replacement_count": replacements,
			"generation_mode":   "standard",
			"used_agent":        false,
			"constraints":       constraints,
		}, s.einoModel)
		return &StageOutput{
			Result:              fmt.Sprintf("已在 %d 个文件中执行精确替换", len(generatedFiles)),
			Data:                data,
			Confidence:          1.0,
			RequiresHumanReview: false,
			FilesModified:       modifiedPaths,
		}, nil
	}

	// Collect project context from coordinate/clarify stages
	projectContext := ExtractString(input.StageData, "project_context")
	if projectContext == "" {
		projectContext = ExtractString(input.StageData, "key_files_content")
	}
	if shouldUseFocusedContext(input.StageData, subTasks, locations, originalFiles) {
		projectContext = ""
		log.Printf("[Generate] using focused context from located files; project context omitted")
	}
	log.Printf("[Generate] project context length=%d chars", len(projectContext))

	// Build system prompt with style DNA, preferences, and fix loop context
	systemPrompt, prompt, err := s.renderPrompts(requirement, design, subTasks, locations, originalFiles, projectContext, constraints, input)
	if err != nil {
		log.Printf("[Generate] prompt render failed: %v", err)
		return nil, fmt.Errorf("generate: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Generate] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))

	// Decide whether to use Agent mode based on task complexity.
	// For trivial/simple tasks (e.g. generate a single md document) the
	// overhead of multiple tool-calling rounds is wasteful — standard
	// single-shot mode is 5-10x faster and far cheaper.
	useAgent := s.cfg.Pipeline.UseAgent && readWS != nil && shouldUseAgentMode(input)

	if useAgent {
		log.Printf("[Generate] ====== attempting ReAct Agent generation ======")
		output, agentErr := s.processWithAgent(ctx, input, systemPrompt, prompt)
		if agentErr == nil {
			return output, nil
		}
		log.Printf("[Generate] Agent generation failed: %v", agentErr)
		log.Printf("[Generate] ====== falling back to standard generation ======")
		// Fall through to standard mode below
	} else {
		log.Printf("[Generate] ====== using standard mode (complexity-based decision) ======")
	}

	log.Printf("[Generate] ====== calling LLM in standard mode ======")

	resp, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		log.Printf("[Generate] LLM call failed: %v", err)
		return nil, fmt.Errorf("generate: LLM call failed: %w", err)
	}

	log.Printf("[Generate] LLM response received: len=%d", len(resp))

	// Parse generated files from the response
	generatedFiles := s.extractGeneratedFiles(resp)
	if len(generatedFiles) == 0 {
		// Try alternate format: fenced code blocks with file paths
		generatedFiles = s.extractFencedFiles(resp)
	}
	if len(generatedFiles) == 0 {
		// Final fallback: detect document-generation requests and wrap the
		// entire response as a single markdown file. This handles cases like
		// "生成一个md文档总结该项目" where the LLM emits prose markdown
		// instead of using the <<<FILE>>> envelope.
		generatedFiles = s.wrapAsDocumentIfApplicable(input, resp)
	}
	if len(generatedFiles) == 0 {
		return nil, fmt.Errorf("generate: model response did not contain any generated files")
	}
	generatedFiles = filterGeneratedFilesByConstraints(generatedFiles, constraints)
	if len(generatedFiles) == 0 {
		return nil, fmt.Errorf("generate: generated files violate hard constraints")
	}

	var modifiedPaths []string
	for path := range generatedFiles {
		modifiedPaths = append(modifiedPaths, path)
	}

	log.Printf("[Generate] ====== generate stage complete: files=%d ======", len(generatedFiles))

	data := AttachModelMetrics(map[string]interface{}{
		"generated_files": generatedFiles,
		"raw_output":      TruncateString(resp, s.cfg.Context.LLMResponseMax),
		"generation_mode": "standard",
		"used_agent":      false,
		"constraints":     constraints,
	}, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("已生成 %d 个文件", len(generatedFiles)),
		Data:                data,
		Confidence:          0.75,
		RequiresHumanReview: true,
		FilesModified:       modifiedPaths,
	}, nil
}

// processWithAgent uses Eino's ReAct agent with tools (read, write, edit, shell, grep, glob)
// to generate code iteratively. The agent can read existing files, edit them, write new files,
// run tests, and fix issues - all within a single LLM call loop.
func (s *GenerateStage) processWithAgent(ctx context.Context, input *StageInput, systemPrompt, prompt string) (*StageOutput, error) {
	// Inject PipelineID into context so tools can associate permission requests
	ctx = context.WithValue(ctx, eino_tool.PipelineIDKey, input.PipelineID)

	// Build the tool set from the workspace
	// Use workspace from input if available (for sandbox isolation), else fall back to stage's workspace
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}

	// Create a FileTracker to record which files the Agent writes via tools.
	// This lets the develop stage know which files already exist on disk.
	tracker := eino_tool.NewFileTracker()

	// Create a DoomLoopDetector to catch repetitive tool calls and nudge the LLM
	// to try a different approach instead of looping forever.
	doomDetector := NewDoomLoopDetector()

	tools := eino_tool.NewToolSet(ws, input.PermHandler,
		eino_tool.WithFileTracker(tracker),
		eino_tool.WithDoomLoopChecker(doomDetector),
	)

	// Build an enhanced system prompt specifically for Agent mode
	// Render agent prompt from skill YAML
	var agentSystemPrompt string
	{
		ws := input.Workspace
		if ws == nil {
			ws = s.ws
		}
		fileTree := ""
		if ws != nil {
			if ft, ftErr := ws.FileTree(); ftErr == nil {
				fileTree = TruncateString(ft, s.cfg.Context.FileTreeMax)
			}
		}
		agentData := map[string]any{
			"BaseSystemPrompt": systemPrompt,
			"FileTree":         fileTree,
		}
		var agentErr error
		agentSystemPrompt, agentErr = s.skill.RenderAgentPrompt(agentData)
		if agentErr != nil {
			return nil, fmt.Errorf("generate: render agent prompt: %w", agentErr)
		}
		if agentSystemPrompt == "" {
			agentSystemPrompt = systemPrompt
		}
	}

	maxSteps := s.cfg.Pipeline.AgentMaxSteps
	if maxSteps <= 0 {
		maxSteps = 30
	}

	// Create ReAct agent with tool-calling chat model
	agent, err := react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: s.einoModel,
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: tools,
		},
		MessageModifier: func(ctx context.Context, msgs []*schema.Message) []*schema.Message {
			return append([]*schema.Message{
				schema.SystemMessage(agentSystemPrompt),
			}, msgs...)
		},
		MaxStep: maxSteps,
	})
	if err != nil {
		log.Printf("[Generate] failed to create ReAct Agent: %v", err)
		return nil, fmt.Errorf("generate: create agent: %w", err)
	}

	log.Printf("[Generate] ReAct Agent created: tools=%d, max_steps=%d", len(tools), maxSteps)

	// Prepare the initial message
	messages := []*schema.Message{
		schema.UserMessage(prompt),
	}

	log.Printf("[Generate] ====== starting ReAct Agent loop ======")
	result, err := agent.Generate(ctx, messages)
	if err != nil {
		log.Printf("[Generate] ReAct Agent execution failed: %v", err)
		return nil, fmt.Errorf("generate: agent execution failed: %w", err)
	}

	log.Printf("[Generate] ReAct Agent completed: content_len=%d", len(result.Content))

	// Parse generated files from the agent's final response
	generatedFiles := s.extractGeneratedFiles(result.Content)
	if len(generatedFiles) == 0 {
		generatedFiles = s.extractFencedFiles(result.Content)
	}

	generatedFiles = filterGeneratedFilesByConstraints(generatedFiles, ExtractStringSlice(input.StageData, "constraints"))
	var modifiedPaths []string
	for path := range generatedFiles {
		modifiedPaths = append(modifiedPaths, path)
	}

	// Collect files actually written by the Agent's tools
	agentWrittenFiles := filterPathsByConstraints(tracker.Files(), ExtractStringSlice(input.StageData, "constraints"))
	log.Printf("[Generate] ====== Agent generation complete: %d text files, %d tool-written files ======", len(generatedFiles), len(agentWrittenFiles))

	// Merge: tool-written files are the source of truth for FilesModified.
	// generated_files from text parsing are kept as fallback context.
	allModified := agentWrittenFiles
	if len(allModified) == 0 {
		// Agent wrote via text output, not tools
		allModified = modifiedPaths
	}

	data := AttachModelMetrics(map[string]interface{}{
		"generated_files":     generatedFiles,
		"agent_written_files": agentWrittenFiles,
		"raw_output":          TruncateString(result.Content, s.cfg.Context.LLMResponseMax),
		"generation_mode":     "agent",
		"used_agent":          true,
		"constraints":         ExtractStringSlice(input.StageData, "constraints"),
	}, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("Agent 已生成 %d 个文件（其中 %d 个通过工具写入）", len(generatedFiles), len(agentWrittenFiles)),
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: true,
		FilesModified:       allModified,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill YAML.
func (s *GenerateStage) renderPrompts(requirement, design string, subTasks, locations []interface{}, originalFiles map[string]string, projectContext string, constraints []string, input *StageInput) (string, string, error) {
	if s.skill == nil {
		return "", "", fmt.Errorf("generate stage requires skill YAML (no hardcoded fallback)")
	}
	data := map[string]any{
		"Requirement":       requirement,
		"Design":            design,
		"SubTasks":          subTasks,
		"Locations":         locations,
		"OriginalFiles":     originalFiles,
		"ProjectContext":    projectContext,
		"StyleDNA":          s.extractStyleDNA(input.Workspace),
		"Preferences":       s.loadPreferences(input.Workspace),
		"Constraints":       constraints,
		"FixLoopContext":    s.buildFixLoopPrompt(input.StageData),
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

func shouldUseFocusedContext(data map[string]interface{}, subTasks, locations []interface{}, originalFiles map[string]string) bool {
	if len(originalFiles) == 0 {
		return false
	}
	complexity := ExtractString(data, "complexity")
	if complexity == "trivial" || complexity == "simple" {
		return true
	}
	return len(subTasks) == 0 && len(locations) == 0 && len(originalFiles) <= 2
}

// shouldUseAgentMode decides whether the generate stage should use the
// multi-step ReAct Agent (tool calling) or standard single-shot LLM call.
//
// Standard mode is preferred when:
//   - complexity is "trivial" or "simple" (single-file change, no cross-module)
//   - the requirement is to generate a single document (md/report/readme)
//   - there is exactly one sub-task and no locate output (single targeted file)
//
// Agent mode is justified for complex tasks where the LLM genuinely needs to
// explore the project, run searches, and iteratively write multiple files.
func shouldUseAgentMode(input *StageInput) bool {
	if input == nil || input.StageData == nil {
		return true // unknown — keep previous default
	}
	data := input.StageData
	complexity := strings.ToLower(ExtractString(data, "complexity"))
	if complexity == "trivial" || complexity == "simple" {
		log.Printf("[Generate] skipping Agent mode: complexity=%q", complexity)
		return false
	}

	// Document-only tasks: a single md/txt/readme/report file. The Agent's
	// tool-calling rounds are pure overhead here.
	requirement := strings.ToLower(ExtractString(data, "user_story"))
	if requirement == "" {
		requirement = strings.ToLower(input.UserInput)
	}
	docKeywords := []string{"md 文档", "markdown", "总结", "readme", "说明", "文档", "报告", "report", "summary"}
	docHits := 0
	for _, kw := range docKeywords {
		if strings.Contains(requirement, kw) {
			docHits++
		}
	}
	subTasks := ExtractSubTaskMaps(data)
	if docHits >= 1 && len(subTasks) <= 1 {
		log.Printf("[Generate] skipping Agent mode: document-generation task (keyword hits=%d, sub_tasks=%d)", docHits, len(subTasks))
		return false
	}

	// Single sub-task with no locate data — straightforward targeted change.
	if len(subTasks) == 1 {
		locations, _ := data["locations"].([]interface{})
		if len(locations) == 0 {
			log.Printf("[Generate] skipping Agent mode: single sub-task, no locate data")
			return false
		}
	}

	return true
}

func (s *GenerateStage) tryExactReplacement(userInput, requirement string, filePaths []string, originalFiles map[string]string) (map[string]string, int) {
	if len(originalFiles) == 0 {
		return nil, 0
	}
	instruction := strings.TrimSpace(userInput + "\n" + requirement)
	target, oldText, newText := parseExactReplacement(instruction)
	if oldText == "" || oldText == newText {
		return nil, 0
	}

	result := make(map[string]string)
	total := 0
	for path, content := range originalFiles {
		if target != "" && !pathMatchesTarget(path, target) {
			continue
		}
		count := strings.Count(content, oldText)
		if count == 0 {
			continue
		}
		result[path] = strings.ReplaceAll(content, oldText, newText)
		total += count
	}
	if total == 0 {
		return nil, 0
	}
	return result, total
}

func parseExactReplacement(text string) (target, oldText, newText string) {
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?is)(?:replace|change|update)\s+([^\r\n]+?)\s+(?:with|to)\s+([^\r\n]+?)(?:\s+(?:in|inside)\s+([^\s]+))?(?:[\r\n]|$)`),
		regexp.MustCompile(`(?is)(?:in|inside)\s+([^\s]+)\s+(?:replace|change|update)\s+([^\r\n]+?)\s+(?:with|to)\s+([^\r\n]+?)(?:[\r\n]|$)`),
	}
	if m := patterns[0].FindStringSubmatch(text); len(m) == 4 {
		return cleanReplacementToken(m[1]), cleanReplacementToken(m[2]), cleanReplacementToken(m[3])
	}
	if m := patterns[1].FindStringSubmatch(text); len(m) >= 3 {
		if len(m) >= 4 {
			target = cleanReplacementToken(m[3])
		}
		return target, cleanReplacementToken(m[1]), cleanReplacementToken(m[2])
	}
	return "", "", ""
}

func cleanReplacementToken(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "'\""+"`"+" ,.;:()[]{}<>")
	return strings.TrimSuffix(s, ".")
}

func pathMatchesTarget(path, target string) bool {
	if target == "" {
		return true
	}
	pathLower := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	targetLower := strings.ToLower(strings.ReplaceAll(target, "\\", "/"))
	if pathLower == targetLower || strings.HasSuffix(pathLower, "/"+targetLower) {
		return true
	}
	pathBase := pathLower
	if idx := strings.LastIndex(pathBase, "/"); idx >= 0 {
		pathBase = pathBase[idx+1:]
	}
	targetBase := targetLower
	if idx := strings.LastIndex(targetBase, "/"); idx >= 0 {
		targetBase = targetBase[idx+1:]
	}
	return pathBase == targetBase
}

// extractGeneratedFiles parses <<<FILE: path>>>...<<<ENDFILE>>> format.
func (s *GenerateStage) extractGeneratedFiles(text string) map[string]string {
	return parseGeneratedFileBlocks(text)
}

// extractFencedFiles tries to extract files from code blocks with path headers.
func (s *GenerateStage) extractFencedFiles(text string) map[string]string {
	return parseFencedFileBlocks(text)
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

// wrapAsDocumentIfApplicable detects document-generation requests (e.g. "生成
// 一个 md 文档总结") and wraps the LLM's free-form markdown response into a
// single .md file so downstream stages have something to write. Returns an
// empty map when the request does not look like a document task.
func (s *GenerateStage) wrapAsDocumentIfApplicable(input *StageInput, content string) map[string]string {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	requirement := ExtractString(input.StageData, "user_story")
	if requirement == "" {
		requirement = input.UserInput
	}
	lower := strings.ToLower(requirement)
	keywords := []string{"md", "markdown", "文档", "总结", "报告", "report", "readme", "说明"}
	matched := false
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			matched = true
			break
		}
	}
	if !matched {
		return nil
	}
	log.Printf("[Generate] wrapping markdown response as a document file")
	// Pick a filename. Prefer README/SUMMARY when explicitly requested,
	// otherwise use PROJECT_OVERVIEW.md.
	fileName := "PROJECT_OVERVIEW.md"
	switch {
	case strings.Contains(lower, "readme"):
		fileName = "README.md"
	case strings.Contains(lower, "总结") || strings.Contains(lower, "summary"):
		fileName = "PROJECT_SUMMARY.md"
	case strings.Contains(lower, "报告") || strings.Contains(lower, "report"):
		fileName = "PROJECT_REPORT.md"
	}
	return map[string]string{fileName: content}
}

func (s *GenerateStage) extractStyleDNA(ws *workspace.Workspace) string {
	if ws == nil {
		ws = s.ws
	}
	if ws == nil || s.cfg == nil || !s.cfg.Style.Enabled {
		return ""
	}
	// Read a few Go files to extract coding style patterns
	extensions := []string{".go"}
	style, err := ws.ReadFilesForContext(extensions, 8192)
	if err != nil || style == "" {
		return ""
	}
	return TruncateString(style, s.cfg.Context.StyleMax)
}

func (s *GenerateStage) loadPreferences(ws *workspace.Workspace) string {
	if ws == nil {
		ws = s.ws
	}
	if ws == nil || s.cfg == nil || !s.cfg.Preference.Enabled {
		return ""
	}
	prefPath := ".super-individual/preferences.md"
	result, err := ws.ReadFile(prefPath)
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
		iter := ExtractInt(m, "current_iteration")
		if iter > 0 {
			maxIter := ExtractInt(m, "max_iterations")
			lastErr, _ := m["last_error"].(string)
			lastFix, _ := m["last_fix"].(string)
			return fmt.Sprintf("This is fix attempt %d of %d.\nPrevious error:\n%s\nPrevious fix applied:\n%s\n",
				iter, maxIter, lastErr, lastFix)
		}
	}
	return ""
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

func filterLocationMapsForGenerate(locations []interface{}, constraints []string) []interface{} {
	if len(locations) == 0 || len(constraints) == 0 {
		return locations
	}
	out := make([]interface{}, 0, len(locations))
	for _, loc := range locations {
		m, ok := loc.(map[string]interface{})
		if !ok {
			continue
		}
		if pathAllowedByConstraints(ExtractString(m, "file_path"), constraints) {
			out = append(out, loc)
		}
	}
	return out
}
