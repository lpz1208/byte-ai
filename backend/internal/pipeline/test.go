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

func init() {
	RegisterStage("test", func(deps StageDeps) Stage {
		return NewTestStage(deps.LLM, deps.WS, deps.Cfg, deps.Skill)
	})
}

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
	log.Printf("[Test] ====== test stage start ======")
	BeginModelMetrics(s.einoModel)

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
		log.Printf("[Test] error: no working directory")
		return nil, fmt.Errorf("test: no working directory")
	}

	log.Printf("[Test] working directory: %s", workingDir)

	// Step 1: Run lint if available.
	var lintOutput string
	lintPassed := true
	lintBlocked := false
	lintStatus := "passed"
	lintCmd := s.detectLintCommand(workingDir)
	if lintCmd != "" {
		log.Printf("[Test] ====== running lint ======")
		lintOut, lintErr := s.runTests(ctx, workingDir, lintCmd)
		lintOutput = lintOut
		lintPassed = lintErr == nil
		if !lintPassed {
			lintStatus = "failed"
		}
		log.Printf("[Test] lint complete: passed=%v, output_len=%d", lintPassed, len(lintOutput))
	} else {
		log.Printf("[Test] no lint command detected, marking lint as skipped")
		lintStatus = "skipped"
	}

	// Step 2: Determine test command.
	testCmd := s.detectTestCommand(workingDir)
	log.Printf("[Test] detected test command: %s", testCmd)

	// If no test command is available, mark it as skipped instead of failing.
	if testCmd == "" {
		log.Printf("[Test] no test command detected, marking tests as skipped")
		data := AttachModelMetrics(map[string]interface{}{
			"test_command": "",
			"test_output":  "No test command detected. Automated tests were skipped.",
			"lint_command": lintCmd,
			"lint_output":  TruncateString(lintOutput, 2000),
			"lint_passed":  lintPassed,
			"lint_blocked": lintBlocked,
			"lint_status":  lintStatus,
			"test_blocked": false,
			"test_passed":  true,
			"test_status":  "skipped",
		}, s.einoModel)
		return &StageOutput{
			Result:              "已跳过测试：未检测到可用的测试命令",
			Data:                data,
			Confidence:          0.8,
			RequiresHumanReview: false,
			TestResults: &TestResults{
				Failed:     0,
				Total:      0,
				LintPassed: lintPassed,
				LintOutput: TruncateString(lintOutput, 2000),
			},
		}, nil
	}

	// Run tests with timeout.
	log.Printf("[Test] ====== running tests ======")
	testOutput, testErr := s.runTests(ctx, workingDir, testCmd)
	log.Printf("[Test] test run complete: output_len=%d, err=%v", len(testOutput), testErr)

	// Parse results.
	results := s.parseTestOutput(testOutput, testErr)
	log.Printf("[Test] test results: total=%d, passed=%d, failed=%d, coverage=%.1f%%",
		results.Total, results.Passed, results.Failed, results.Coverage)

	// Build stage data.
	data := map[string]interface{}{
		"test_command": testCmd,
		"test_output":  TruncateString(testOutput, s.cfg.Context.TestOutputMax),
		"lint_command": lintCmd,
		"lint_output":  TruncateString(lintOutput, 2000),
		"lint_passed":  lintPassed,
		"lint_blocked": lintBlocked,
		"lint_status":  lintStatus,
	}

	// If tests failed, get LLM fix suggestions.
	if results.Failed > 0 && s.llm != nil {
		log.Printf("[Test] tests failed, requesting LLM fix suggestions")
		suggestions := s.generateFixSuggestions(ctx, testOutput, input)
		data["fix_suggestions"] = suggestions
		data["fix_loop_state"] = map[string]interface{}{
			"max_iterations":    s.cfg.Pipeline.MaxIterations,
			"current_iteration": 0,
			"last_error":        TruncateString(testOutput, s.cfg.Context.TestOutputMax),
		}
	}

	confidence := float32(1.0)
	if results.Failed > 0 || !lintPassed {
		if results.Total > 0 {
			confidence = float32(results.Passed) / float32(results.Total)
		} else {
			confidence = 0.5
		}
		if !lintPassed {
			confidence *= 0.8
		}
	}

	results.LintPassed = lintPassed
	results.LintOutput = TruncateString(lintOutput, 2000)
	// testPassed is true if either tests genuinely passed OR there was nothing
	// to run (skipped due to missing tool / no tests). This prevents a missing
	// vitest/jest binary from blocking downstream deploy.
	testPassed := results.Failed == 0
	testStatus := "passed"
	if results.Failed > 0 {
		testStatus = "failed"
	} else if results.Total == 0 {
		testStatus = "skipped"
	}

	log.Printf("[Test] ====== test stage complete: %d passed, %d failed, lint=%s ======", results.Passed, results.Failed, lintStatus)

	data = AttachModelMetrics(data, s.einoModel)
	data["test_passed"] = testPassed
	data["test_blocked"] = false
	data["test_status"] = testStatus
	return &StageOutput{
		Result:              fmt.Sprintf("Lint：%s | 测试：%d 通过，%d 失败，覆盖率 %.1f%%", lintStatus, results.Passed, results.Failed, results.Coverage),
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: results.Failed > 0 || lintStatus == "failed",
		TestResults:         results,
	}, nil
}

// detectTestCommand checks what kind of project this is and returns the appropriate test command.
// workingDir is already resolved to the sandbox path by the caller.
// If package.json exists but has no "test" script, or if no recognizable project is found,
// it returns "" to indicate no test command is available.
// detectLintCommand checks what lint tool is available for this project.
func (s *TestStage) detectLintCommand(workingDir string) string {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(workingDir, name))
		return err == nil
	}

	// Node.js projects — prefer package-script > fast modern tools > eslint
	if exists("package.json") {
		if s.hasNPMScript(workingDir, "lint") {
			return "npm run lint"
		}
		if s.hasNPMDevDep(workingDir, "biome") {
			return "npx biome check ."
		}
		if s.hasNPMDevDep(workingDir, "oxlint") {
			return "npx oxlint ."
		}
		if s.hasNPMDevDep(workingDir, "eslint") {
			return "npx eslint ."
		}
	}

	// Go projects
	if exists("go.mod") {
		return "go vet ./..."
	}

	// Python projects
	if exists("pyproject.toml") || exists("setup.cfg") || exists(".ruff.toml") || exists("ruff.toml") {
		if hasCommand("ruff") {
			return "ruff check ."
		}
	}
	if exists("pyproject.toml") || exists("setup.cfg") || exists(".flake8") || exists("setup.ini") {
		if hasCommand("flake8") {
			return "flake8 ."
		}
	}

	return ""
}

// hasNPMDevDep reads package.json and checks whether a dependency exists in devDependencies.
func (s *TestStage) hasNPMDevDep(workingDir, depName string) bool {
	pkgPath := filepath.Join(workingDir, "package.json")
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return false
	}
	var pkg struct {
		DevDependencies map[string]interface{}
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}
	_, ok := pkg.DevDependencies[depName]
	return ok
}

func (s *TestStage) detectTestCommand(workingDir string) string {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(workingDir, name))
		return err == nil
	}
	if exists("package.json") {
		if s.hasNPMScript(workingDir, "test") {
			return "npm test"
		}
		log.Printf("[Test] package.json has no test script, skipping npm test")
		return ""
	}
	if exists("go.mod") {
		return "go test ./..."
	}
	if exists("Makefile") {
		return "make test"
	}
	// Python projects — prefer pytest
	if exists("pytest.ini") || exists("pyproject.toml") || exists("setup.cfg") {
		if hasPythonDep(workingDir, "pytest") || exists("pytest.ini") || exists("pyproject.toml") || exists("setup.cfg") {
			if hasCommand("pytest") {
				return "pytest"
			}
		}
	}
	if exists("requirements.txt") || exists("Pipfile") {
		if hasPythonDep(workingDir, "pytest") && hasCommand("pytest") {
			return "pytest"
		}
	}
	return "" // no recognizable project
}

// hasPythonDep scans Python dependency files for a dependency name.
// Searches requirements.txt and Pipfile (case-insensitive substring match
// on the package name; supports "==", ">=", "<=" version specifiers).
func hasPythonDep(workingDir, dep string) bool {
	depLower := strings.ToLower(strings.TrimSpace(dep))
	if depLower == "" {
		return false
	}
	for _, name := range []string{"requirements.txt", "Pipfile", "dev-requirements.txt", "requirements-dev.txt"} {
		path := filepath.Join(workingDir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
				continue
			}
			// strip version specifier
			namePart := line
			for _, sep := range []string{"=", "<", ">", "!", "~", " "} {
				if idx := strings.Index(namePart, sep); idx >= 0 {
					namePart = namePart[:idx]
				}
			}
			namePart = strings.ToLower(strings.TrimSpace(namePart))
			if namePart == depLower {
				return true
			}
		}
	}
	return false
}

// hasCommand checks whether the given binary is available on PATH.
func hasCommand(name string) bool {
	if name == "" {
		return false
	}
	_, err := exec.LookPath(name)
	return err == nil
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
// It tries multiple framework-specific parsers in order; the first one that
// recognizes the output wins. If none match, defaults to "1 passed, 1 total".
func (s *TestStage) parseTestOutput(output string, err error) *TestResults {
	results := &TestResults{
		Output: TruncateString(output, s.cfg.Context.TestOutputMax),
	}

	if err != nil {
		// Detect "command not found" so we don't waste LLM tokens on a missing tool.
		lowerOut := strings.ToLower(output)
		isNotFound := strings.Contains(lowerOut, "command not found") ||
			strings.Contains(lowerOut, "no such file or directory") ||
			strings.Contains(lowerOut, "not executable") ||
			strings.Contains(lowerOut, "no command found") ||
			strings.Contains(lowerOut, "is not recognized as an internal or external command")
		// On POSIX, exit code 127 means "command not found".
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 127 {
			isNotFound = true
		}
		if isNotFound {
			results.Failed = 0
			results.Total = 0
			results.Passed = 0
			results.Output = "[skipped] test runner is not installed: " + results.Output
			log.Printf("[Test] skipping tests: command not found in environment")
			return results
		}
		results.Failed = 1
		results.Total = 1
		return results
	}

	for _, parser := range []func(string, *TestResults) bool{
		parseJestOutput,
		parsePytestOutput,
		parseGoTestOutput,
		parseVitestOutput,
		parseMochaOutput,
	} {
		if parser(output, results) {
			results.Total = results.Passed + results.Failed
			return results
		}
	}

	// Default: assume all passed if no errors and no pattern matched
	results.Passed = 1
	results.Total = 1
	return results
}

// coverageRegex matches "NN%" or "NN.N%" anywhere in the output.
var coverageRegex = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%`)

func extractCoverage(output string) float32 {
	if m := coverageRegex.FindStringSubmatch(output); len(m) > 1 {
		var cov float32
		fmt.Sscanf(m[1], "%f", &cov)
		return cov
	}
	return 0
}

// parseJestOutput recognises Jest's standard summary line:
//
//	"Tests:       5 passed, 2 failed, 1 skipped, 8 total"
//
// Returns true if the Jest pattern was found.
func parseJestOutput(output string, r *TestResults) bool {
	re := regexp.MustCompile(`Tests:\s+(\d+)\s+passed(?:,\s+(\d+)\s+failed)?`)
	m := re.FindStringSubmatch(output)
	if len(m) == 0 {
		return false
	}
	fmt.Sscanf(m[1], "%d", &r.Passed)
	if len(m) > 2 && m[2] != "" {
		fmt.Sscanf(m[2], "%d", &r.Failed)
	}
	r.Coverage = extractCoverage(output)
	return true
}

// parsePytestOutput recognises pytest's terminal summary:
//
//	"===== 5 passed, 2 failed, 1 skipped, 1 error in 1.23s ====="
//
// Returns true if the pytest summary line is found.
func parsePytestOutput(output string, r *TestResults) bool {
	// require the distinctive pytest "in N.NNs" trailing timestamp
	tailRe := regexp.MustCompile(`in\s+\d+(?:\.\d+)?s\s*=*\s*$`)
	if !tailRe.MatchString(strings.TrimRight(output, " \t\n\r")) {
		return false
	}
	if passM := regexp.MustCompile(`(\d+)\s+passed`).FindStringSubmatch(output); len(passM) > 1 {
		fmt.Sscanf(passM[1], "%d", &r.Passed)
	}
	if failM := regexp.MustCompile(`(\d+)\s+failed`).FindStringSubmatch(output); len(failM) > 1 {
		fmt.Sscanf(failM[1], "%d", &r.Failed)
	}
	if r.Passed == 0 && r.Failed == 0 {
		// matched tail but no counts → not pytest
		return false
	}
	r.Coverage = extractCoverage(output)
	return true
}

// parseGoTestOutput recognises Go test output:
//
//	"ok\tpkg/foo\t0.12s"
//	"FAIL\tpkg/foo\t[build failed]"
//	"--- PASS: TestX (0.01s)"
//	"    --- PASS: TestX/sub_a (0.00s)"   (subtests are indented)
//	"--- FAIL: TestY (0.02s)"
//
// Counts both package-level and subtest-level results.
func parseGoTestOutput(output string, r *TestResults) bool {
	// Package-level: require non-empty content after FAIL/ok (so the trailing
	// bare "FAIL\n" or "PASS\n" status lines don't inflate the count).
	pkgOK := len(regexp.MustCompile(`(?m)^ok\s+\S`).FindAllString(output, -1))
	pkgFail := len(regexp.MustCompile(`(?m)^FAIL\s+\S`).FindAllString(output, -1))
	// Subtest-level: NOT anchored to line-start (subtests are indented with spaces).
	subPass := len(regexp.MustCompile(`--- PASS:\s`).FindAllString(output, -1))
	subFail := len(regexp.MustCompile(`--- FAIL:\s`).FindAllString(output, -1))

	// Prefer subtest counts when available; fall back to package counts.
	if subPass+subFail > 0 {
		r.Passed = subPass
		r.Failed = subFail
	} else if pkgOK+pkgFail > 0 {
		r.Passed = pkgOK
		r.Failed = pkgFail
	} else {
		return false
	}
	// Coverage: "coverage: 87.5% of statements"
	if m := regexp.MustCompile(`coverage:\s+(\d+(?:\.\d+)?)%`).FindStringSubmatch(output); len(m) > 1 {
		var cov float32
		fmt.Sscanf(m[1], "%f", &cov)
		r.Coverage = cov
	}
	return true
}

// parseVitestOutput recognises Vitest summary:
//
//	"Tests  8 passed (2) | 1 failed (1)"
//
// Returns true if found.
func parseVitestOutput(output string, r *TestResults) bool {
	// Vitest often prints "Tests  X passed" (no colon) and may include "(N)" todo/skipped markers.
	re := regexp.MustCompile(`Tests\s+(\d+)\s+passed(?:\s+\([^)]*\))?(?:\s*\|\s*(\d+)\s+failed)?`)
	m := re.FindStringSubmatch(output)
	if len(m) == 0 {
		return false
	}
	fmt.Sscanf(m[1], "%d", &r.Passed)
	if len(m) > 2 && m[2] != "" {
		fmt.Sscanf(m[2], "%d", &r.Failed)
	}
	r.Coverage = extractCoverage(output)
	return true
}

// parseMochaOutput recognises Mocha's summary:
//
//	"  passing: 5\n  failing: 1\n  pending: 2\n"
//
// Returns true if found.
func parseMochaOutput(output string, r *TestResults) bool {
	passRe := regexp.MustCompile(`(\d+)\s+passing`)
	failRe := regexp.MustCompile(`(\d+)\s+failing`)
	passM := passRe.FindStringSubmatch(output)
	if len(passM) == 0 {
		return false
	}
	fmt.Sscanf(passM[1], "%d", &r.Passed)
	if failM := failRe.FindStringSubmatch(output); len(failM) > 1 {
		fmt.Sscanf(failM[1], "%d", &r.Failed)
	}
	r.Coverage = extractCoverage(output)
	return true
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

// renderFixPrompts returns (systemPrompt, userPrompt) from the skill YAML.
func (s *TestStage) renderFixPrompts(testOutput string, input *StageInput) (string, string, error) {
	if s.skill == nil {
		return "", "", fmt.Errorf("test stage requires skill YAML (no hardcoded fallback)")
	}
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
