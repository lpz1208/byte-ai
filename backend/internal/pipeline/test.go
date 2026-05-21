package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

// TestStage runs automated tests and collects results.
// If tests fail, it calls the LLM to generate fix suggestions but does NOT auto-retry.
type TestStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewTestStage constructs a TestStage.
func NewTestStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *TestStage {
	return &TestStage{llm: c, ws: ws, cfg: cfg}
}

func (s *TestStage) Name() string    { return "test" }
func (s *TestStage) Type() StageType { return StageTypeTest }
func (s *TestStage) HumanIntervention() *InterventionPoint {
	return nil // testing is automatic
}

// Process executes the test stage.
func (s *TestStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	workingDir := input.WorkingDir
	if workingDir == "" && s.ws != nil {
		workingDir = s.ws.RootPath()
	}
	if workingDir == "" {
		return nil, fmt.Errorf("test: no working directory")
	}

	// Determine test command
	testCmd := s.detectTestCommand(workingDir)

	// Run tests with timeout
	testOutput, testErr := s.runTests(ctx, workingDir, testCmd)

	// Parse results
	results := s.parseTestOutput(testOutput, testErr)

	// Build stage data
	data := map[string]interface{}{
		"test_command": testCmd,
		"test_output":  TruncateString(testOutput, 8000),
	}

	// If tests failed, get LLM fix suggestions
	if results.Failed > 0 && s.llm != nil {
		suggestions := s.generateFixSuggestions(ctx, testOutput, input)
		data["fix_suggestions"] = suggestions
		data["fix_loop_state"] = map[string]interface{}{
			"max_iterations":     s.cfg.Pipeline.MaxIterations,
			"current_iteration":  0,
			"last_error":         TruncateString(testOutput, 2000),
		}
	}

	confidence := float32(1.0)
	if results.Failed > 0 {
		confidence = float32(results.Passed) / float32(results.Total)
	}

	return &StageOutput{
		Result:              fmt.Sprintf("Tests: %d passed, %d failed, %.1f%% coverage", results.Passed, results.Failed, results.Coverage),
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: results.Failed > 0,
		TestResults:         results,
	}, nil
}

// detectTestCommand checks what kind of project this is and returns the appropriate test command.
func (s *TestStage) detectTestCommand(workingDir string) string {
	// Check for package.json (Node.js)
	if s.ws != nil {
		if s.ws.Exists("package.json") {
			return "npm test"
		}
		if s.ws.Exists("go.mod") {
			return "go test ./..."
		}
		if s.ws.Exists("Makefile") {
			return "make test"
		}
	}
	return "npm test" // default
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
		Output: TruncateString(output, 10000),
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

	systemPrompt := "You are a senior developer analyzing test failures. Provide concise fix suggestions."
	prompt := fmt.Sprintf("The following test failures occurred:\n\n%s\n\nProvide specific code fix suggestions.",
		TruncateString(testOutput, 4000))

	suggestions, _, err := s.llm.Chat(prompt, systemPrompt)
	if err != nil {
		return fmt.Sprintf("Failed to generate fix suggestions: %v", err)
	}
	return suggestions
}
