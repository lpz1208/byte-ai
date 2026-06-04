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
	msg := "请回答澄清问题以便流水线继续执行。"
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
	log.Printf("[Clarify] ====== 需求分析阶段开始 ======")
	log.Printf("[Clarify] 用户输入: %s", TruncateString(input.UserInput, s.cfg.Context.LogPreviewMax))

	select {
	case <-ctx.Done():
		log.Printf("[Clarify] 上下文已取消，退出")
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
			log.Printf("[Clarify] 文件树获取成功: %d 字符", len(fileTree))
		} else {
			log.Printf("[Clarify] 文件树获取失败: %v", err)
		}
		// Read key files for context (README, package.json, config files, etc.)
		keyFilesContent = s.readKeyFiles(ws, fileTree)
		log.Printf("[Clarify] 关键文件内容: %d 字符", len(keyFilesContent))
	} else {
		log.Printf("[Clarify] 无工作空间上下文")
	}

	// Build prompt data with workspace coordination context if available
	promptData := map[string]any{
		"UserInput":       input.UserInput,
		"FileTree":        truncateFileTree(fileTree, s.cfg.Context.FileTreeMax),
		"KeyFilesContent": keyFilesContent,
	}
	if input.WorkspaceContext != "" {
		promptData["WorkspaceContext"] = input.WorkspaceContext
		log.Printf("[Clarify] 包含工作空间协调上下文: %d 字符", len(input.WorkspaceContext))
	}

	// Check if this is a resume after human answered clarification questions
	if answers, ok := input.HumanInputs["clarify"]; ok && answers != "" {
		log.Printf("[Clarify] 检测到人工回答，进入恢复模式")
		return s.resumeWithAnswers(ctx, input, answers, fileTree)
	}

	// Render prompts from skill or fallback to hardcoded
	log.Printf("[Clarify] 开始渲染提示词 (使用 skill: %v)", s.skill != nil)
	systemPrompt, userPrompt, err := s.renderPrompts(promptData)
	if err != nil {
		log.Printf("[Clarify] 渲染提示词失败: %v", err)
		return nil, fmt.Errorf("clarify: render prompts: %w", err)
	}
	log.Printf("[Clarify] 提示词渲染完成: system_prompt_len=%d, user_prompt_len=%d", len(systemPrompt), len(userPrompt))

	// 调用 LLM
	log.Printf("[Clarify] ====== 开始调用 LLM ======")
	resp, err := s.llmChat(ctx, userPrompt, systemPrompt, input.StreamCallback)
	if err != nil {
		log.Printf("[Clarify] LLM 调用失败: %v", err)
		return nil, fmt.Errorf("clarify: LLM call failed: %w", err)
	}
	log.Printf("[Clarify] LLM 调用完成: 响应长度=%d 字符", len(resp))
	log.Printf("[Clarify] LLM 响应预览: %s", TruncateString(resp, s.cfg.Context.LogPreviewMax))

	// 解析结果
	log.Printf("[Clarify] 开始解析 LLM 响应")
	data, err := s.parseClarification(resp)
	if err != nil {
		log.Printf("[Clarify] 解析响应失败: %v", err)
		return nil, fmt.Errorf("clarify: parse response: %w", err)
	}

	questions, _ := data["questions"].([]string)
	requiresHuman := len(questions) > 0
	complexity, _ := data["complexity"].(string)

	log.Printf("[Clarify] 解析完成: user_story=%s, complexity=%s, questions=%d, requires_human=%v",
		TruncateString(fmt.Sprintf("%v", data["user_story"]), s.cfg.Context.LogPreviewMax), complexity, len(questions), requiresHuman)
	log.Printf("[Clarify] ====== 需求分析阶段结束 ======")

	result := fmt.Sprintf("需求分析完成: %v", data["user_story"])
	// Pass file tree and key files content to downstream stages
	data["file_tree"] = truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
	data["key_files_content"] = keyFilesContent

	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          0.85,
		RequiresHumanReview: requiresHuman,
	}, nil
}

func (s *ClarifyStage) resumeWithAnswers(ctx context.Context, input *StageInput, answers, fileTree string) (*StageOutput, error) {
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
			"用户最初的需求：\n%s\n\n系统生成了以下澄清问题：\n%v\n\n用户给出了以下回答：\n%s\n\n"+
				"请结合用户的回答，生成更新后的结构化 JSON 需求分析。questions 数组应为空，因为所有问题都已回答。",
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

	return &StageOutput{
		Result:              fmt.Sprintf("需求分析完成（含回答）: %v", data["user_story"]),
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
	sb.WriteString("你是一位资深的需求分析师。根据用户的自然语言描述，输出结构化的需求分析 JSON。\n\n")
	sb.WriteString("## 输出格式\n")
	sb.WriteString("请只返回一个 JSON 对象，放在 ```json``` 代码块中，包含以下字段：\n")
	sb.WriteString("- user_story: 字符串 — 简洁的用户故事，格式为「作为一个<角色>，我想要<功能>，以便<价值>」\n")
	sb.WriteString("- acceptance_criteria: 字符串数组 — 可验证的验收标准\n")
	sb.WriteString("- affected_areas: 字符串数组 — 涉及的模块/包/页面\n")
	sb.WriteString("- questions: 字符串数组 — 对模糊之处的澄清问题（如果需求已经清晰则为空数组）\n")
	sb.WriteString("- complexity: 字符串 — 取值为 \"trivial\"、\"simple\"、\"normal\"、\"complex\" 之一\n")
	sb.WriteString("  - trivial: 单行修改或配置调整\n")
	sb.WriteString("  - simple: 单个函数或小功能，无跨模块影响\n")
	sb.WriteString("  - normal: 子系统内多文件变更\n")
	sb.WriteString("  - complex: 跨模块变更、新增 API、数据库迁移\n\n")
	return sb.String()
}

// buildSystemPromptWithFileTree builds the system prompt with file tree and key files content
func (s *ClarifyStage) buildSystemPromptWithFileTree(fileTree, keyFilesContent string) string {
	base := s.buildSystemPrompt("")

	if fileTree != "" {
		base += "## 项目文件结构\n"
		base += "```\n"
		base += truncateFileTree(fileTree, s.cfg.Context.FileTreeMax)
		base += "\n```\n\n"
		base += "请结合文件结构准确识别 affected_areas。\n\n"
	}

	if keyFilesContent != "" {
		base += "## 关键项目文件\n\n"
		base += keyFilesContent
		base += "\n"
	}

	return base
}

func (s *ClarifyStage) buildInitialPrompt(userInput string) string {
	prompt := fmt.Sprintf("分析以下需求，输出结构化的 JSON 需求分析：\n\n%s", userInput)
	return prompt
}


func (s *ClarifyStage) parseClarification(raw string) (map[string]interface{}, error) {
	var parsed struct {
		UserStory          string   `json:"user_story"`
		AcceptanceCriteria []string `json:"acceptance_criteria"`
		AffectedAreas      []string `json:"affected_areas"`
		Questions          []string `json:"questions"`
		Complexity         string   `json:"complexity"`
	}

	if err := ParseJSONRobust(raw, &parsed); err != nil {
		return nil, err
	}

	switch parsed.Complexity {
	case "trivial", "simple", "normal", "complex":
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
	}
	return data, nil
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
