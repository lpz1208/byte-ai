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
	subTasksRaw := ExtractSubTaskMaps(input.StageData)
	subTasks := make([]interface{}, len(subTasksRaw))
	for i, t := range subTasksRaw {
		subTasks[i] = t
	}
	locations := extractLocationsForGenerate(input.StageData)

	log.Printf("[Generate] requirement: %s", TruncateString(requirement, s.cfg.Context.LogPreviewMax))
	log.Printf("[Generate] subtasks=%d, locations=%d", len(subTasks), len(locations))

	// Read original files that will be modified
	filePaths := ExtractStringSlice(input.StageData, "file_paths")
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
		}, s.einoModel)
		return &StageOutput{
			Result:              fmt.Sprintf("Applied exact replacement in %d files", len(generatedFiles)),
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
	systemPrompt, prompt, err := s.renderPrompts(requirement, design, subTasks, locations, originalFiles, projectContext, input)
	if err != nil {
		log.Printf("[Generate] prompt render failed: %v", err)
		return nil, fmt.Errorf("generate: render prompts: %w", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	log.Printf("[Generate] prompts ready: system_len=%d, user_len=%d", len(systemPrompt), len(prompt))

	// If agent mode is enabled and workspace is available, try ReAct Agent first.
	// On failure (e.g. exceeds max steps), fall back to standard single-shot mode.
	if s.cfg.Pipeline.UseAgent && readWS != nil {
		log.Printf("[Generate] ====== attempting ReAct Agent generation ======")
		output, agentErr := s.processWithAgent(ctx, input, systemPrompt, prompt)
		if agentErr == nil {
			return output, nil
		}
		log.Printf("[Generate] Agent generation failed: %v", agentErr)
		log.Printf("[Generate] ====== falling back to standard generation ======")
		// Fall through to standard mode below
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
		return nil, fmt.Errorf("generate: model response did not contain any generated files")
	}

	var modifiedPaths []string
	for path := range generatedFiles {
		modifiedPaths = append(modifiedPaths, path)
	}

	log.Printf("[Generate] ====== generate stage complete: files=%d ======", len(generatedFiles))

	data := AttachModelMetrics(map[string]interface{}{
		"generated_files": generatedFiles,
		"raw_output":      TruncateString(resp, s.cfg.Context.LLMResponseMax),
	}, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("Generated %d files", len(generatedFiles)),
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
	agentSystemPrompt := s.buildAgentSystemPrompt(systemPrompt, input)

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

	var modifiedPaths []string
	for path := range generatedFiles {
		modifiedPaths = append(modifiedPaths, path)
	}

	// Collect files actually written by the Agent's tools
	agentWrittenFiles := tracker.Files()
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
	}, s.einoModel)
	return &StageOutput{
		Result:              fmt.Sprintf("Agent generated %d files (%d via tools)", len(generatedFiles), len(agentWrittenFiles)),
		Data:                data,
		Confidence:          0.80,
		RequiresHumanReview: true,
		FilesModified:       allModified,
	}, nil
}

// renderPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *GenerateStage) renderPrompts(requirement, design string, subTasks, locations []interface{}, originalFiles map[string]string, projectContext string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"Requirement":       requirement,
			"Design":            design,
			"SubTasks":          subTasks,
			"Locations":         locations,
			"OriginalFiles":     originalFiles,
			"ProjectContext":    projectContext,
			"StyleDNA":          s.extractStyleDNA(input.Workspace),
			"Preferences":       s.loadPreferences(input.Workspace),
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
	return s.buildSystemPrompt(originalFiles, input), s.buildPrompt(requirement, design, subTasks, locations, originalFiles, projectContext), nil
}

// buildAgentSystemPrompt creates a system prompt specifically for Agent mode.
// It includes tool usage instructions, the project file tree, and workflow guidance
// so the LLM knows HOW to use tools and WHAT files exist in the project.
func (s *GenerateStage) buildAgentSystemPrompt(basePrompt string, input *StageInput) string {
	var sb strings.Builder

	sb.WriteString(basePrompt)
	sb.WriteString("\n\n")

	// Tool usage instructions
	sb.WriteString("## Available Tools\n\n")
	sb.WriteString("You have access to the following tools. Use them to read existing code, understand the project, and write your changes:\n\n")

	sb.WriteString("1. **file_read** 闂?Read any file in the project. Pass a relative path (e.g. \"src/App.vue\").\n")
	sb.WriteString("   - Use `offset` and `limit` parameters for large files.\n")
	sb.WriteString("   - You can also read directories to see their contents.\n")
	sb.WriteString("   - IMPORTANT: Always read a file before editing it.\n\n")

	sb.WriteString("2. **file_write** 闂?Write a complete file (creates or overwrites). Pass relative path and full content.\n")
	sb.WriteString("   - Creates parent directories automatically.\n")
	sb.WriteString("   - Use this for creating new files.\n\n")

	sb.WriteString("3. **file_edit** 闂?Edit an existing file by replacing exact text. Pass filePath, old_string, new_string.\n")
	sb.WriteString("   - The old_string must match EXACTLY (including whitespace and indentation).\n")
	sb.WriteString("   - Prefer this over file_write for small changes to existing files.\n\n")

	sb.WriteString("4. **shell** 闂?Execute a shell command (e.g. npm install, npm test, go build).\n")
	sb.WriteString("   - Commands run in the project workspace directory.\n\n")

	sb.WriteString("5. **grep** 闂?Search for a regex pattern across files. Useful for finding usages.\n\n")

	sb.WriteString("6. **glob** 闂?List files matching a pattern (e.g. \"**/*.vue\", \"src/**/*.ts\").\n\n")

	// Workflow guidance
	sb.WriteString("## Workflow\n\n")
	sb.WriteString("Follow this workflow for every task:\n\n")
	sb.WriteString("1. **Understand the project** 闂?Use `file_read` to read key files (README.md, package.json, main entry points).\n")
	sb.WriteString("2. **Locate relevant code** 闂?Use `grep` and `glob` to find files related to the task.\n")
	sb.WriteString("3. **Read before writing** 闂?Always `file_read` a file before editing it.\n")
	sb.WriteString("4. **Write code** 闂?Use `file_write` for new files, `file_edit` for changes to existing files.\n")
	sb.WriteString("5. **Verify** 闂?Use `shell` to run tests or build commands if applicable.\n\n")
	// CRITICAL: force the agent to produce a final text response
	sb.WriteString("## CRITICAL: Finishing the Task\n\n")
	sb.WriteString("After you have written all files, you MUST produce a final text response (NOT a tool call).\n")
	sb.WriteString("Your final response should summarize what you did and list the files created/modified.\n")
	sb.WriteString("If you only return tool calls and never produce a text response, the system will time out.\n")
	sb.WriteString("Do NOT keep calling tools indefinitely. Write the files, then STOP and give a summary.\n\n")

	// Project file tree
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	if ws != nil {
		if fileTree, err := ws.FileTree(); err == nil && fileTree != "" {
			sb.WriteString("## Project File Tree\n\n")
			sb.WriteString("```\n")
			sb.WriteString(TruncateString(fileTree, s.cfg.Context.FileTreeMax))
			sb.WriteString("\n```\n\n")
			sb.WriteString("Use `file_read` to read any file listed above.\n")
		}
	}

	return sb.String()
}

func (s *GenerateStage) buildSystemPrompt(originalFiles map[string]string, input *StageInput) string {
	var sb strings.Builder

	sb.WriteString("You are an expert software developer. Your job is to produce the exact file contents needed to fulfill the requirement.\n\n")
	sb.WriteString("CRITICAL RULES:\n")
	sb.WriteString("1. Modify existing files directly 闂?output the MODIFIED file contents, NOT helper scripts or automation tools.\n")
	sb.WriteString("2. Only create new files when adding genuinely new features or modules.\n")
	sb.WriteString("3. Always use real file paths from the project structure.\n")
	sb.WriteString("4. Write COMPLETE file contents, not partial snippets.\n\n")

	// Style DNA injection
	if styleDNA := s.extractStyleDNA(input.Workspace); styleDNA != "" {
		sb.WriteString("## Project Coding Style\n")
		sb.WriteString(styleDNA)
		sb.WriteString("\n\n")
	}

	// Preference rules injection
	if prefs := s.loadPreferences(input.Workspace); prefs != "" {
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
	sb.WriteString("- Add or update tests only when the requested change warrants it or the project already has a clear test setup.\n")
	sb.WriteString("- Do not invent package scripts or dependencies for a trivial edit unless they are required by the task.\n")

	return sb.String()
}

func (s *GenerateStage) buildPrompt(requirement, design string, subTasks []interface{}, locations []interface{}, originalFiles map[string]string, projectContext string) string {
	var sb strings.Builder

	// Inject project context FIRST so LLM knows the actual codebase
	if projectContext != "" {
		sb.WriteString("### Project Context (actual source files from the project)\n")
		sb.WriteString(projectContext)
		sb.WriteString("\n")
	}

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
				title := ExtractString(m, "title")
				desc := ExtractString(m, "description")
				difficulty := ExtractString(m, "difficulty")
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
				taskTitle := ExtractString(m, "task_title")
				filePath := ExtractString(m, "file_path")
				changeType := ExtractString(m, "change_type")
				targetFunc := ExtractString(m, "target_function")
				sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", taskTitle, filePath, changeType, targetFunc))
			}
		}
		sb.WriteString("\n")
	}

	if len(originalFiles) > 0 {
		sb.WriteString("### Original File Contents (for reference)\n")
		for path, content := range originalFiles {
			sb.WriteString(fmt.Sprintf("#### %s\n```\n%s\n```\n\n", path, TruncateString(content, s.cfg.Context.ContentMax)))
		}
	}

	sb.WriteString("Generate the complete files now.\n")
	sb.WriteString("If verification is useful, prefer the project's existing scripts and test framework. For trivial edits, keep the change limited to the requested files.\n")
	return sb.String()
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
