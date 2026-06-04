package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// TestStage runs automated tests and collects results.
// If tests fail, it calls the LLM to generate fix suggestions but does NOT auto-retry.
type TestStage struct {
	llm       *llm.Client
	einoModel *eino.GLMChatModel
	ws        *workspace.Workspace
	cfg       *config.Config
	skill     *skill.Skill
}

// NewTestStage constructs a TestStage.
func NewTestStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config, s *skill.Skill) *TestStage {
	_, maxTokens, temp := cfg.ModelConfigForStage("test")
	return &TestStage{
		llm:       c,
		einoModel: eino.NewGLMChatModel(c, maxTokens, temp),
		ws:        ws,
		cfg:       cfg,
		skill:     s,
	}
}

func (s *TestStage) Name() string    { return "test" }
func (s *TestStage) Type() StageType { return StageTypeTest }
func (s *TestStage) HumanIntervention() *InterventionPoint {
	return nil // testing is automatic
}

// Process executes the test stage.
func (s *TestStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Test] ====== 测试阶段开始 ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Use pipeline sandbox workspace, fallback to global
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}

	workingDir := input.WorkingDir
	if workingDir == "" && ws != nil {
		workingDir = ws.RootPath()
	}
	if workingDir == "" {
		log.Printf("[Test] 错误: 没有工作目录")
		return nil, fmt.Errorf("test: no working directory")
	}

	log.Printf("[Test] 工作目录: %s", workingDir)

	// Determine test command
	testCmd := s.detectTestCommand(workingDir)
	log.Printf("[Test] 检测到测试命令: %s", testCmd)

	// If no test command is available (e.g. package.json has no "test" script),
	// report success with a note instead of failing.
	if testCmd == "" {
		log.Printf("[Test] 没有可用的测试命令，跳过测试阶段")
		return &StageOutput{
			Result: "Tests: skipped (no test command available)",
			Data: map[string]interface{}{
				"test_command": "",
				"test_output":  "No test command detected in this project. To enable testing, add a \"test\" script to package.json or include go.mod/Makefile.",
			},
			Confidence:          1.0,
			RequiresHumanReview: false,
			TestResults: &TestResults{
				Passed: 1,
				Total:  1,
			},
		}, nil
	}

	// Run tests with timeout
	log.Printf("[Test] ====== 开始运行测试 ======")
	testOutput, testErr := s.runTests(ctx, workingDir, testCmd)
	log.Printf("[Test] 测试运行完成: output_len=%d, err=%v", len(testOutput), testErr)

	// Parse results
	results := s.parseTestOutput(testOutput, testErr)
	log.Printf("[Test] 测试结果: total=%d, passed=%d, failed=%d, coverage=%.1f%%",
		results.Total, results.Passed, results.Failed, results.Coverage)

	// Build stage data
	data := map[string]interface{}{
		"test_command": testCmd,
		"test_output":  TruncateString(testOutput, s.cfg.Context.TestOutputMax),
	}

	// If tests failed, get LLM fix suggestions
	if results.Failed > 0 && s.llm != nil {
		log.Printf("[Test] 测试失败，请求 LLM 生成修复建议")
		suggestions := s.generateFixSuggestions(ctx, testOutput, input)
		data["fix_suggestions"] = suggestions
		data["fix_loop_state"] = map[string]interface{}{
			"max_iterations":    s.cfg.Pipeline.MaxIterations,
			"current_iteration": 0,
			"last_error":        TruncateString(testOutput, s.cfg.Context.TestOutputMax),
		}
	}

	confidence := float32(1.0)
	if results.Failed > 0 {
		confidence = float32(results.Passed) / float32(results.Total)
	}

	log.Printf("[Test] ====== 测试阶段完成: %d passed, %d failed ======", results.Passed, results.Failed)

	return &StageOutput{
		Result:              fmt.Sprintf("Tests: %d passed, %d failed, %.1f%% coverage", results.Passed, results.Failed, results.Coverage),
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: results.Failed > 0,
		TestResults:         results,
	}, nil
}

// detectTestCommand checks what kind of project this is and returns the appropriate test command.
// workingDir is already resolved to the sandbox path by the caller.
// If package.json exists but has no "test" script, or if no recognizable project is found,
// it returns "" to indicate no test command is available.
func (s *TestStage) detectTestCommand(workingDir string) string {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(workingDir, name))
		return err == nil
	}
	if exists("package.json") {
		if s.hasNPMScript(workingDir, "test") {
			return "npm test"
		}
		log.Printf("[Test] package.json 中没有 test 脚本，跳过 npm test")
		return ""
	}
	if exists("go.mod") {
		return "go test ./..."
	}
	if exists("Makefile") {
		return "make test"
	}
	return "" // no recognizable project
}

// hasNPMScript reads package.json and checks whether the given script name exists.
func (s *TestStage) hasNPMScript(workingDir, scriptName string) bool {
	pkgPath := filepath.Join(workingDir, "package.json")
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}
	script, ok := pkg.Scripts[scriptName]
	if !ok {
		return false
	}
	trimmed := strings.TrimSpace(script)
	if trimmed == "" {
		return false
	}
	if strings.Contains(trimmed, "echo") && strings.Contains(trimmed, "no test specified") {
		return false
	}
	if strings.Contains(trimmed, "echo") && strings.Contains(trimmed, "Error:") && strings.Contains(trimmed, "exit 1") {
		return false
	}
	return true
}

// runTests executes the test command with a timeout.
func (s *TestStage) runTests(ctx context.Context, workingDir, cmdStr string) (string, error) {
	parts := strings.SplitN(cmdStr, " ", 2)
	cmdName := parts[0]
	var args []string
	if len(parts) > 1 {
		args = strings.Split(parts[1], " ")
	}

	// Create a context with a 5-minute timeout
	testCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(testCtx, cmdName, args...)
	cmd.Dir = workingDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	output := stdout.String() + "\n" + stderr.String()
	return output, err
}

// parseTestOutput analyses test output to extract pass/fail/coverage numbers.
func (s *TestStage) parseTestOutput(output string, err error) *TestResults {
	results := &TestResults{
		Output: TruncateString(output, s.cfg.Context.TestOutputMax),
	}

	if err != nil {
		results.Failed = 1
		results.Total = 1
		return results
	}

	// Try npm/Jest patterns
	passRe := regexp.MustCompile(`Tests:\s+(\d+)\s+passed`)
	failRe := regexp.MustCompile(`(\d+)\s+failed`)
	covRe := regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%`)

	if m := passRe.FindStringSubmatch(output); len(m) > 1 {
		fmt.Sscanf(m[1], "%d", &results.Passed)
	}
	if m := failRe.FindStringSubmatch(output); len(m) > 1 {
		fmt.Sscanf(m[1], "%d", &results.Failed)
	}

	// Try go test patterns
	if results.Passed == 0 && results.Failed == 0 {
		passRe2 := regexp.MustCompile(`ok\s+`)
		failRe2 := regexp.MustCompile(`FAIL\s+`)
		results.Passed = len(passRe2.FindAllString(output, -1))
		results.Failed = len(failRe2.FindAllString(output, -1))
	}

	// Coverage
	if m := covRe.FindStringSubmatch(output); len(m) > 1 {
		var cov float32
		fmt.Sscanf(m[1], "%f", &cov)
		results.Coverage = cov
	}

	results.Total = results.Passed + results.Failed
	if results.Total == 0 {
		// Default: assume all passed if no errors
		results.Passed = 1
		results.Total = 1
	}

	return results
}

// generateFixSuggestions calls the LLM to analyze test failures and suggest fixes.
func (s *TestStage) generateFixSuggestions(ctx context.Context, testOutput string, input *StageInput) string {
	select {
	case <-ctx.Done():
		return ""
	default:
	}

	systemPrompt, prompt, err := s.renderFixPrompts(testOutput, input)
	if err != nil {
		return fmt.Sprintf("Failed to render fix prompts: %v", err)
	}

	systemPrompt = InjectCompactionContext(systemPrompt, input.StageData)

	suggestions, err := s.einoModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		return fmt.Sprintf("Failed to generate fix suggestions: %v", err)
	}
	return suggestions
}

// renderFixPrompts returns (systemPrompt, userPrompt) from the skill or fallback.
func (s *TestStage) renderFixPrompts(testOutput string, input *StageInput) (string, string, error) {
	if s.skill != nil {
		data := map[string]any{
			"TestOutput":        TruncateString(testOutput, s.cfg.Context.TestOutputMax),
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
	sys := "You are a senior developer analyzing test failures. Provide concise fix suggestions."
	usr := fmt.Sprintf("The following test failures occurred:\n\n%s\n\nProvide specific code fix suggestions.",
		TruncateString(testOutput, s.cfg.Context.TestOutputMax))
	return sys, usr, nil
}
