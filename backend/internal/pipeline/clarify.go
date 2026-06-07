package pipeline

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// ClarifyStage analyses raw user input, produces a structured requirement,
// and identifies ambiguities that need human clarification.
type ClarifyStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewClarifyStage constructs a ClarifyStage.
func NewClarifyStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *ClarifyStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("clarify")
	return &ClarifyStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
}

func (s *ClarifyStage) Name() string    { return "clarify" }
func (s *ClarifyStage) Type() StageType { return StageTypeClarify }
func (s *ClarifyStage) HumanIntervention() *InterventionPoint {
	msg := "Please answer the clarification questions so the pipeline can continue."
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
	log.Printf("[Clarify] ====== clarify stage start ======")
	log.Printf("[Clarify] user input: %s", TruncateString(input.UserInput, s.cfg.Context.LogPreviewMax))
	BeginModelMetrics(s.einoModel)

	select {
	case <-ctx.Done():
		log.Printf("[Clarify] context canceled")
		return nil, ctx.Err()
	default:
	}

	// Build workspace context
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	fileTree := ""
	keyFilesContent := ""
	if ws != nil {
		if ft, err := ws.FileTree(); err == nil {
			fileTree = ft
			log.Printf("[Clarify] file tree loaded: %d chars", len(fileTree))
		} else {
			log.Printf("[Clarify] file tree load failed: %v", err)
		}
		// Read key files for context (README, package.json, config files, etc.)
		keyFilesContent = s.readKeyFiles(ws, fileTree)
		log.Printf("[Clarify] key file context: %d chars", len(keyFilesContent))
	} else {
		log.Printf("[Clarify] no workspace context available")
	}

	// Build prompt data with workspace coordination context if available
	promptData := map[string]any{
		"UserInput":       input.UserInput,
		"FileTree":        truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
		"KeyFilesContent": keyFilesContent,
	}
	if input.WorkspaceContext != "" {
		promptData["WorkspaceContext"] = input.WorkspaceContext
		log.Printf("[Clarify] workspace context included: %d chars", len(input.WorkspaceContext))
	}

	// Check if this is a resume after human answered clarification questions
	if answers, ok := input.HumanInputs["clarify"]; ok && answers != "" {
		log.Printf("[Clarify] human clarification answers detected, resuming")
		return s.resumeWithAnswers(ctx, input, answers, fileTree)
	}

	// Render prompts from skill or fallback to hardcoded
	log.Printf("[Clarify] rendering prompts (skill: %v)", s.skill != nil)
	systemPrompt, userPrompt, err := s.renderPrompts(promptData)
	if err != nil {
		log.Printf("[Clarify] prompt render failed: %v", err)
		return nil, fmt.Errorf("clarify: render prompts: %w", err)
	}
	log.Printf("[Clarify] prompts rendered: system_prompt_len=%d, user_prompt_len=%d", len(systemPrompt), len(userPrompt))

	// Call LLM.
	log.Printf("[Clarify] ====== calling LLM ======")
	resp, err := s.llmChat(ctx, userPrompt, systemPrompt, input.StreamCallback)
	if err != nil {
		log.Printf("[Clarify] LLM call failed: %v", err)
		return nil, fmt.Errorf("clarify: LLM call failed: %w", err)
	}
	if strings.TrimSpace(resp) == "" && input.StreamCallback != nil {
		log.Printf("[Clarify] empty streaming response, retrying with non-streaming chat")
		resp, err = s.einoModel.Chat(ctx, systemPrompt, userPrompt)
		if err != nil {
			log.Printf("[Clarify] non-streaming retry failed: %v", err)
			return nil, fmt.Errorf("clarify: LLM retry failed: %w", err)
		}
	}
	log.Printf("[Clarify] LLM call complete: response_len=%d", len(resp))
	log.Printf("[Clarify] LLM response preview: %s", TruncateString(resp, s.cfg.Context.LogPreviewMax))

	// Parse the model response.
	log.Printf("[Clarify] parsing LLM response")
	data, err := s.parseClarification(resp)
	if err != nil {
		log.Printf("[Clarify] parse response failed, using fallback clarification: %v", err)
		data = s.fallbackClarification(input.UserInput, resp)
	}

	questions, _ := data["questions"].([]string)
	requiresHuman := len(questions) > 0
	complexity, _ := data["complexity"].(string)

	log.Printf("[Clarify] parse complete: user_story=%s, complexity=%s, questions=%d, requires_human=%v",
		TruncateString(fmt.Sprintf("%v", data["user_story"]), s.cfg.Context.LogPreviewMax), complexity, len(questions), requiresHuman)
	log.Printf("[Clarify] ====== clarify stage complete ======")

	result := fmt.Sprintf("Clarification complete: %v", data["user_story"])
	// Pass file tree and key files content to downstream stages
	data["file_tree"] = truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
	data["key_files_content"] = keyFilesContent
	data = AttachModelMetrics(data, s.einoModel)

	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          0.85,
		RequiresHumanReview: requiresHuman,
	}, nil
}

func (s *ClarifyStage) resumeWithAnswers(ctx context.Context, input *StageInput, answers, fileTree string) (*StageOutput, error) {
	BeginModelMetrics(s.einoModel)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Build workspace context
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	keyFilesContent := ""
	if ws != nil {
		keyFilesContent = s.readKeyFiles(ws, fileTree)
	}

	tplData := map[string]any{
		"UserInput":       input.UserInput,
		"FileTree":        truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
		"KeyFilesContent": keyFilesContent,
		"Questions":       fmt.Sprintf("%v", extractPrevQuestions(input.StageData)),
		"Answers":         answers,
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
		systemPrompt = s.buildSystemPromptWithFileTree(fileTree, keyFilesContent)
		prompt = fmt.Sprintf(
			"Original request:\n%s\n\nClarification questions:\n%v\n\nUser answers:\n%s\n\nReturn updated clarification JSON with questions as an empty array.",
			input.UserInput,
			extractPrevQuestions(input.StageData),
			answers,
		)
	}

	resp, err := s.llmChat(ctx, prompt, systemPrompt, input.StreamCallback)
	if err != nil {
		return nil, fmt.Errorf("clarify: resume LLM call failed: %w", err)
	}

	data, err := s.parseClarification(resp)
	if err != nil {
		return nil, fmt.Errorf("clarify: parse resumed response: %w", err)
	}

	data["questions"] = []string{}
	// Pass file tree and key files content to downstream stages
	data["file_tree"] = truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
	data["key_files_content"] = keyFilesContent
	data = AttachModelMetrics(data, s.einoModel)

	return &StageOutput{
		Result:              fmt.Sprintf("Clarification complete with answers: %v", data["user_story"]),
		Data:                data,
		Confidence:          0.95,
		RequiresHumanReview: false,
	}, nil
}

// llmChat calls the LLM via Eino ChatModel with streaming if a callback is provided.
func (s *ClarifyStage) llmChat(ctx context.Context, prompt, systemMsg string, cb func(string)) (string, error) {
	if cb != nil {
		return s.einoModel.ChatStream(ctx, systemMsg, prompt, cb)
	}
	return s.einoModel.Chat(ctx, systemMsg, prompt)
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
	// Fallback without skill - use enhanced prompt with key files
	fileTree, _ := data["FileTree"].(string)
	keyFiles, _ := data["KeyFilesContent"].(string)
	return s.buildSystemPromptWithFileTree(fileTree, keyFiles), s.buildInitialPrompt(data["UserInput"].(string)), nil
}

func truncateFileTree(fileTree string, maxLen int) string {
	if fileTree == "" {
		return ""
	}
	return TruncateString(fileTree, maxLen)
}

// Fallback methods used when no skill is loaded.

func (s *ClarifyStage) buildSystemPrompt(fileTree string) string {
	var sb strings.Builder
	sb.WriteString("You are a senior requirements analyst. Convert the user's request into structured JSON.\n\n")
	sb.WriteString("## Output Format\n")
	sb.WriteString("Return only one JSON object inside a ```json``` code block with these fields:\n")
	sb.WriteString("- user_story: string, concise statement of the request\n")
	sb.WriteString("- acceptance_criteria: array of verifiable criteria\n")
	sb.WriteString("- affected_areas: array of likely modules, packages, pages, or files\n")
	sb.WriteString("- questions: array of clarification questions; empty when the request is clear\n")
	sb.WriteString("- complexity: one of \"analysis\", \"trivial\", \"simple\", \"normal\", \"complex\"\n")
	sb.WriteString("- task_type: one of \"analysis\" or \"implementation\"\n")
	sb.WriteString("- read_only: boolean, true for summarize, analyze, explain, inspect, or report requests\n\n")
	sb.WriteString("Use complexity \"analysis\", task_type \"analysis\", and read_only true when the user asks for a project summary, analysis, explanation, or report without asking for code changes.\n")
	return sb.String()
}

// buildSystemPromptWithFileTree builds the system prompt with file tree and key files content
func (s *ClarifyStage) buildSystemPromptWithFileTree(fileTree, keyFilesContent string) string {
	base := s.buildSystemPrompt("")

	if fileTree != "" {
		base += "## Project File Tree\n"
		base += "```\n"
		base += truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
		base += "\n```\n\n"
		base += "Use this file tree to identify affected_areas accurately.\n\n"
	}

	if keyFilesContent != "" {
		base += "## Key Project Files\n\n"
		base += keyFilesContent
		base += "\n"
	}

	return base
}

func (s *ClarifyStage) buildInitialPrompt(userInput string) string {
	prompt := fmt.Sprintf("Analyze the following request and return structured JSON clarification:\n\n%s", userInput)
	return prompt
}

func (s *ClarifyStage) parseClarification(raw string) (map[string]interface{}, error) {
	var parsed struct {
		UserStory          string   `json:"user_story"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		AffectedAreas      []string `json:"affected_areas"`
		Questions          []string `json:"questions"`
		Complexity         string   `json:"complexity"`
		TaskType           string   `json:"task_type"`
		ReadOnly           bool     `json:"read_only"`
	}

	if err := ParseJSONRobust(raw, &parsed); err != nil {
		return nil, err
	}

	taskType := strings.ToLower(strings.TrimSpace(parsed.TaskType))
	readOnly := parsed.ReadOnly || taskType == "analysis" || isReadOnlyAnalysisTask(parsed.UserStory)
	if readOnly {
		parsed.Complexity = ComplexityAnalysis
		taskType = "analysis"
	} else if taskType == "" {
		taskType = "implementation"
	}

	switch parsed.Complexity {
	case ComplexityAnalysis, "trivial", "simple", "normal", "complex":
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
		"task_type":           taskType,
		"read_only":           readOnly,
	}
	return data, nil
}

func (s *ClarifyStage) fallbackClarification(userInput, raw string) map[string]interface{} {
	userStory := strings.TrimSpace(userInput)
	if userStory == "" {
		userStory = "Analyze the current project"
	}
	taskType := "implementation"
	readOnly := false
	complexity := ComplexityNormal
	if isReadOnlyAnalysisTask(userStory) {
		taskType = "analysis"
		readOnly = true
		complexity = ComplexityAnalysis
	}
	return map[string]interface{}{
		"user_story":          userStory,
		"acceptance_criteria": []string{"Produce a useful response for the user's request."},
		"affected_areas":      []string{},
		"questions":           []string{},
		"complexity":          complexity,
		"task_type":           taskType,
		"read_only":           readOnly,
		"raw_clarify":         raw,
		"fallback_clarify":    true,
	}
}

func isReadOnlyAnalysisTask(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	keywords := []string{
		"总结", "分析", "解释", "介绍", "说明", "梳理", "报告", "overview", "summarize",
		"summary", "analyze", "analyse", "explain", "describe", "report", "read only", "read-only",
	}
	for _, keyword := range keywords {
		if strings.Contains(lower, keyword) {
			return true
		}
	}
	return false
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

// readKeyFiles reads important project files to give AI better context.
// It looks for README, package.json, go.mod, requirements.txt, config files, etc.
func (s *ClarifyStage) readKeyFiles(ws *workspace.Workspace, fileTree string) string {
	if ws == nil {
		return ""
	}

	// Key files to look for (in priority order)
	keyFileNames := []string{
		"README.md", "README.txt", "README",
		"package.json", "package-lock.json",
		"go.mod", "go.sum",
		"requirements.txt", "pyproject.toml", "setup.py",
		"Cargo.toml", "Cargo.lock",
		"pom.xml", "build.gradle",
		"config.yaml", "config.yml", "config.json",
		".env.example", "docker-compose.yml", "Dockerfile",
		"Makefile", "build.sh",
	}

	// Build file map from tree
	lines := strings.Split(fileTree, "\n")
	fileMap := make(map[string]string)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Extract just the filename
		parts := strings.Split(line, "/")
		filename := parts[len(parts)-1]
		fileMap[filename] = line
	}

	// Read found key files (up to 8KB total)
	var budget int64 = int64(s.cfg.Context.KeyFilesBudget)
	var totalSize int64
	var result strings.Builder
	var foundFiles []string

	for _, keyName := range keyFileNames {
		if path, ok := fileMap[keyName]; ok {
			// Read the file
			if readResult, err := ws.ReadFile(path); err == nil && readResult.Error == "" {
				contentSize := int64(len(readResult.Content))

				// Skip if this single file exceeds remaining budget
				if totalSize+contentSize > budget {
					log.Printf("[Clarify] Skipping %s: too large (%d bytes)", path, contentSize)
					continue
				}

				totalSize += contentSize
				foundFiles = append(foundFiles, path)
				result.WriteString(fmt.Sprintf("### %s\n```\n%s\n```\n\n", path, TruncateString(readResult.Content, s.cfg.Context.SingleFileMax)))
			}
		}

		// Stop if we've used enough budget
		if totalSize >= budget-1024 {
			break
		}
	}

	if len(foundFiles) > 0 {
		log.Printf("[Clarify] Read %d key files for context: %v (total: %d bytes)",
			len(foundFiles), foundFiles, totalSize)
	}

	return result.String()
}
