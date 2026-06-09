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

func init() {
	RegisterStage("clarify", func(deps StageDeps) Stage {
		return NewClarifyStage(deps.LLM, deps.WS, deps.Cfg, deps.Skill)
	})
}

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
	data["constraints"] = mergeConstraints(ExtractStringSlice(data, "constraints"), inferHardConstraints(input.UserInput, ExtractString(data, "user_story"), strings.Join(ExtractStringSlice(data, "acceptance_criteria"), "\n")))

	questions, _ := data["questions"].([]string)
	requiresHuman := len(questions) > 0
	complexity, _ := data["complexity"].(string)

	log.Printf("[Clarify] parse complete: user_story=%s, complexity=%s, questions=%d, requires_human=%v",
		TruncateString(fmt.Sprintf("%v", data["user_story"]), s.cfg.Context.LogPreviewMax), complexity, len(questions), requiresHuman)
	log.Printf("[Clarify] ====== clarify stage complete ======")

	result := fmt.Sprintf("需求澄清完成：%v", data["user_story"])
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

	if s.skill == nil {
		return nil, fmt.Errorf("clarify: skill YAML is required (no hardcoded fallback)")
	}
	systemPrompt, err = s.skill.RenderSystemPrompt(tplData)
	if err != nil {
		return nil, fmt.Errorf("clarify: render system prompt: %w", err)
	}
	prompt, err = s.skill.RenderResumePrompt(tplData)
	if err != nil {
		return nil, fmt.Errorf("clarify: render resume prompt: %w", err)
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
	data["constraints"] = mergeConstraints(ExtractStringSlice(data, "constraints"), inferHardConstraints(input.UserInput, answers, ExtractString(data, "user_story"), strings.Join(ExtractStringSlice(data, "acceptance_criteria"), "\n")))
	// Pass file tree and key files content to downstream stages
	data["file_tree"] = truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
	data["key_files_content"] = keyFilesContent
	data = AttachModelMetrics(data, s.einoModel)

	return &StageOutput{
		Result:              fmt.Sprintf("已结合回答完成需求澄清：%v", data["user_story"]),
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

// renderPrompts returns (systemPrompt, userPrompt) from the skill YAML.
func (s *ClarifyStage) renderPrompts(data map[string]any) (string, string, error) {
	if s.skill == nil {
		return "", "", fmt.Errorf("clarify stage requires skill YAML (no hardcoded fallback)")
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

func truncateFileTree(fileTree string, maxLen int) string {
	if fileTree == "" {
		return ""
	}
	return TruncateString(fileTree, maxLen)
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
		Constraints        []string `json:"constraints"`
	}

	if err := ParseJSONRobust(raw, &parsed); err != nil {
		return nil, err
	}

	taskType := strings.ToLower(strings.TrimSpace(parsed.TaskType))

	// Trust the LLM's explicit read_only / task_type judgment. The keyword
	// heuristic (isReadOnlyAnalysisTask) is fall-back only — it must NOT
	// override the LLM, otherwise compound requests like "生成一份项目总结 md"
	// get misclassified as analysis because the noun "总结" matches.
	llmSaysReadOnly := parsed.ReadOnly || taskType == "analysis"
	llmSaysImplement := !parsed.ReadOnly && taskType == "implementation"

	readOnly := false
	if llmSaysReadOnly {
		readOnly = true
		parsed.Complexity = ComplexityAnalysis
		taskType = "analysis"
	} else if llmSaysImplement {
		readOnly = false
		taskType = "implementation"
	} else {
		// LLM gave no clear signal — use conservative keyword fallback.
		// We only set read_only here; we never override a clear LLM signal.
		if isReadOnlyAnalysisTask(parsed.UserStory) {
			readOnly = true
			parsed.Complexity = ComplexityAnalysis
			taskType = "analysis"
		} else {
			taskType = "implementation"
		}
	}

	// Safety net: if the LLM said read_only=true but the user story /
	// acceptance criteria contain a STRONG file-production signal
	// (e.g. "生成 xxx 文档", "创建 xxx 文件"), the LLM contradicted itself.
	// In that case, override to implementation — better to run generate
	// than to silently drop a file the user wanted.
	//
	// This is intentionally NARROW: it only fires on clear file-production
	// patterns (action verb + file-type noun), so it won't second-guess
	// genuine analysis requests like "解释项目架构".
	if readOnly {
		if signalsFileProduction(parsed.UserStory, parsed.AcceptanceCriteria) {
			log.Printf("[Clarify] LLM marked read_only=true but user story / acceptance_criteria contain strong file-production signal; overriding to implementation")
			readOnly = false
			taskType = "implementation"
			// Restore a sane complexity default — analysis was forced above,
			// pick the lightest implementation complexity.
			if parsed.Complexity == ComplexityAnalysis {
				parsed.Complexity = "simple"
			}
		}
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
		"constraints":         mergeConstraints(parsed.Constraints, inferHardConstraints(parsed.UserStory, strings.Join(parsed.AcceptanceCriteria, "\n"))),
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
		"constraints":         inferHardConstraints(userStory),
		"raw_clarify":         raw,
		"fallback_clarify":    true,
	}
}

// isReadOnlyAnalysisTask is a conservative fall-back heuristic that fires
// only when the LLM gave no explicit read_only / task_type signal.
//
// IMPORTANT: this list is intentionally NARROW. Words like "总结/分析/报告/说明"
// are NOT here because they appear in implementation requests too (e.g.
// "生成一份项目总结 md"). Better to miss a fallback analysis classification
// (LLM will usually classify correctly anyway) than to wrongly force an
// implementation task into analysis mode.
//
// The keywords kept here are almost unambiguously query-only.
func isReadOnlyAnalysisTask(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	// Phrasal Chinese queries that strongly indicate read-only intent.
	phrases := []string{
		"解释一下", "解释下", "解释这", "解释这个",
		"介绍一下", "介绍下", "介绍这",
		"梳理一下", "梳理下",
		"看一下", "看下",
		"理解一下",
	}
	for _, p := range phrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	// English keywords that are almost always read-only.
	englishKeywords := []string{
		"read only", "read-only", "overview only",
	}
	for _, k := range englishKeywords {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

// signalsFileProduction detects STRONG evidence that the user wants the
// system to produce a new file (i.e. an implementation task), even when
// the LLM mistakenly classified it as analysis.
//
// A signal fires when BOTH:
//  1. An action verb (生成/创建/写/做/产出/...) appears, AND
//  2. A file-type noun (文档/md/markdown/文件/报告/README/...) appears nearby.
//
// This is the narrowest possible safety net — it only catches the specific
// contradiction pattern "LLM said read-only, but user clearly asked for a
// file". It does NOT classify anything by itself; it only overrides self-
// contradicting LLM output.
func signalsFileProduction(userStory string, acceptanceCriteria []string) bool {
	combined := strings.ToLower(userStory + " " + strings.Join(acceptanceCriteria, " "))

	// Action verbs that strongly indicate "produce a file".
	actionVerbs := []string{
		"生成", "创建", "新增", "添加", "写", "编写", "实现", "做", "制作", "产出", "输出", "保存", "建立", "新建",
		"generate", "create", "add", "write", "implement", "make", "build", "produce", "save", "establish",
	}
	// File-type nouns that strongly indicate a tangible file output.
	fileNouns := []string{
		"文档", "文件", "md", "markdown", "readme", "报告", "总结文档", "说明文档",
		"document", "file", "report",
	}

	hasAction := false
	for _, v := range actionVerbs {
		if strings.Contains(combined, v) {
			hasAction = true
			break
		}
	}
	if !hasAction {
		return false
	}
	for _, n := range fileNouns {
		if strings.Contains(combined, n) {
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
