package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/super-individual/backend/internal/config"
)

// --- detectTestCommand ---

// helper: create a temp dir and write a file with content.
func writeProjectFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectTestCommand_Go(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "go.mod", "module example\n\ngo 1.23\n")
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "go test ./..." {
		t.Fatalf("detectTestCommand(go.mod) = %q, want %q", got, "go test ./...")
	}
}

func TestDetectTestCommand_NPMWithTest(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"scripts":{"test":"jest"}}`)
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "npm test" {
		t.Fatalf("detectTestCommand(npm-with-test) = %q, want %q", got, "npm test")
	}
}

func TestDetectTestCommand_NPMMissingTest(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"scripts":{}}`)
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand(npm-no-test) = %q, want empty", got)
	}
}

func TestDetectTestCommand_NPMPlaceholderEcho(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`)
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand(npm-placeholder) = %q, want empty", got)
	}
}

func TestDetectTestCommand_NPMPlaceholderAlt(t *testing.T) {
	dir := t.TempDir()
	// npm init creates this variant
	writeProjectFile(t, dir, "package.json", `{"scripts":{"test":"echo \"no test specified\""}}`)
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand(npm-placeholder-alt) = %q, want empty", got)
	}
}

func TestDetectTestCommand_Makefile(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "Makefile", "test:\n\tgo test ./...\n")
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "make test" {
		t.Fatalf("detectTestCommand(Makefile) = %q, want %q", got, "make test")
	}
}

func TestDetectTestCommand_PythonWithPytestIni(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "pytest.ini", "[pytest]\ntestpaths = tests\n")
	stage := &TestStage{}
	got := stage.detectTestCommand(dir)
	// pytest must be on PATH for the command to be returned
	if hasCommand("pytest") {
		if got != "pytest" {
			t.Fatalf("detectTestCommand(pytest.ini, pytest on PATH) = %q, want %q", got, "pytest")
		}
	} else {
		// pytest not installed → should fall through to empty
		if got != "" {
			t.Fatalf("detectTestCommand(pytest.ini, pytest NOT on PATH) = %q, want empty", got)
		}
	}
}

func TestDetectTestCommand_PythonRequirementsTxt(t *testing.T) {
	if !hasCommand("pytest") {
		t.Skip("pytest not on PATH; skipping requirements-driven detection")
	}
	dir := t.TempDir()
	writeProjectFile(t, dir, "requirements.txt", "pytest\nrequests==2.31.0\n")
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "pytest" {
		t.Fatalf("detectTestCommand(requirements-with-pytest) = %q, want %q", got, "pytest")
	}
}

func TestDetectTestCommand_PythonRequirementsTxtWithoutPytest(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "requirements.txt", "requests==2.31.0\nflask\n")
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand(requirements-without-pytest) = %q, want empty", got)
	}
}

func TestDetectTestCommand_UnknownProject(t *testing.T) {
	dir := t.TempDir()
	stage := &TestStage{}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand(empty dir) = %q, want empty", got)
	}
}

// --- detectLintCommand ---

func TestDetectLintCommand_GoVet(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "go.mod", "module example\n")
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "go vet ./..." {
		t.Fatalf("detectLintCommand(go.mod) = %q, want %q", got, "go vet ./...")
	}
}

func TestDetectLintCommand_NPMLintScript(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"scripts":{"lint":"eslint ."}}`)
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "npm run lint" {
		t.Fatalf("detectLintCommand(npm lint script) = %q, want %q", got, "npm run lint")
	}
}

func TestDetectLintCommand_NPMEslintDep(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"devDependencies":{"eslint":"^8.0.0"}}`)
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "npx eslint ." {
		t.Fatalf("detectLintCommand(eslint dep) = %q, want %q", got, "npx eslint .")
	}
}

func TestDetectLintCommand_NPMBiomeBeforeEslint(t *testing.T) {
	// When both biome and eslint are present, biome wins (faster, modern).
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"devDependencies":{"biome":"^1.0.0","eslint":"^8.0.0"}}`)
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "npx biome check ." {
		t.Fatalf("detectLintCommand(biome+eslint) = %q, want %q (biome should win)", got, "npx biome check .")
	}
}

func TestDetectLintCommand_NPMOxlint(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{"devDependencies":{"oxlint":"^0.5.0"}}`)
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "npx oxlint ." {
		t.Fatalf("detectLintCommand(oxlint dep) = %q, want %q", got, "npx oxlint .")
	}
}

func TestDetectLintCommand_Empty(t *testing.T) {
	dir := t.TempDir()
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "" {
		t.Fatalf("detectLintCommand(empty dir) = %q, want empty", got)
	}
}

// --- hasPythonDep ---

func TestHasPythonDep(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "requirements.txt", `
# comment line
pytest
requests==2.31.0
flask>=2.0.0
numpy
`)
	cases := []struct {
		dep  string
		want bool
	}{
		{"pytest", true},
		{"requests", true},
		{"flask", true},
		{"numpy", true},
		{"django", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := hasPythonDep(dir, tc.dep); got != tc.want {
			t.Errorf("hasPythonDep(%q) = %v, want %v", tc.dep, got, tc.want)
		}
	}
}

func TestHasPythonDep_Pipfile(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "Pipfile", `
[packages]
django = "*"
pytest = "*"
`)
	if !hasPythonDep(dir, "pytest") {
		t.Error("hasPythonDep(Pipfile, pytest) = false, want true")
	}
	if hasPythonDep(dir, "flask") {
		t.Error("hasPythonDep(Pipfile, flask) = true, want false")
	}
}

// --- hasNPMScript ---

func TestHasNPMScript(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "package.json", `{
		"scripts": {
			"test": "jest",
			"lint": "eslint .",
			"empty": "",
			"placeholder1": "echo \"Error: no test specified\" && exit 1",
			"placeholder2": "echo \"no test specified\""
		}
	}`)
	stage := &TestStage{}
	cases := []struct {
		script string
		want   bool
	}{
		{"test", true},
		{"lint", true},
		{"empty", false},
		{"placeholder1", false},
		{"placeholder2", false},
		{"missing", false},
	}
	for _, tc := range cases {
		if got := stage.hasNPMScript(dir, tc.script); got != tc.want {
			t.Errorf("hasNPMScript(%q) = %v, want %v", tc.script, got, tc.want)
		}
	}
}

// --- parseTestOutput (multi-framework) ---
//
// parseTestOutput reads s.cfg.Context.TestOutputMax to truncate output, so we
// construct a TestStage with the default config.

func newTestStageWithDefaultConfig() *TestStage {
	return &TestStage{cfg: config.Default()}
}

func TestParseTestOutput_JestPassed(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `PASS  src/foo.test.js
Tests:       5 passed, 2 failed, 8 total
`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 5 || r.Failed != 2 {
		t.Errorf("Jest: passed=%d failed=%d, want 5/2", r.Passed, r.Failed)
	}
	if r.Total != 7 {
		t.Errorf("Jest: total=%d, want 7", r.Total)
	}
}

func TestParseTestOutput_JestAllPassed(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `Tests:       3 passed, 3 total
Coverage: 87.5%
`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 3 || r.Failed != 0 {
		t.Errorf("Jest all-pass: passed=%d failed=%d, want 3/0", r.Passed, r.Failed)
	}
	if r.Coverage != 87.5 {
		t.Errorf("Jest coverage = %v, want 87.5", r.Coverage)
	}
}

func TestParseTestOutput_PytestSummary(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `============================= test session starts =============================
collected 4 items

tests/test_a.py ...F                                                       [100%]

=================================== FAILURES ===================================
__________________________________ test_x ______________________________________

===================================== in 0.12s =====================================
=================== 3 passed, 1 failed in 0.34s ===================`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 3 || r.Failed != 1 {
		t.Errorf("Pytest: passed=%d failed=%d, want 3/1", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_PytestAllPassed(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `================== 5 passed in 1.23s ==================`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 5 || r.Failed != 0 {
		t.Errorf("Pytest all-pass: passed=%d failed=%d, want 5/0", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_PytestSkippedErrors(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `================== 2 passed, 1 skipped, 2 errors in 0.5s ==================`
	r := stage.parseTestOutput(out, nil)
	// errors don't count as "failed" in pytest unless explicitly counted;
	// our regex captures "passed" and "failed" but not "errors" — verify pass count is right.
	if r.Passed != 2 {
		t.Errorf("Pytest skipped/errors: passed=%d, want 2", r.Passed)
	}
}

func TestParseTestOutput_GoPackageOK(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `ok  	example.com/foo/pkg/a	0.123s
ok  	example.com/foo/pkg/b	0.456s
`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 2 || r.Failed != 0 {
		t.Errorf("Go pkg-ok: passed=%d failed=%d, want 2/0", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_GoPackageFail(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `ok  	example.com/foo/pkg/a	0.123s
FAIL	example.com/foo/pkg/b	[build failed]
FAIL
`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 1 || r.Failed != 1 {
		t.Errorf("Go pkg-fail: passed=%d failed=%d, want 1/1", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_GoSubtests(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `=== RUN   TestFoo
--- PASS: TestFoo (0.01s)
    --- PASS: TestFoo/sub_a (0.00s)
    --- PASS: TestFoo/sub_b (0.00s)
=== RUN   TestBar
--- FAIL: TestBar (0.02s)
PASS
coverage: 75.0% of statements
ok  	example.com/foo	0.123s`
	r := stage.parseTestOutput(out, nil)
	// 3 PASS lines (TestFoo + 2 subtests) + 1 FAIL line (TestBar)
	if r.Passed != 3 || r.Failed != 1 {
		t.Errorf("Go subtests: passed=%d failed=%d, want 3/1", r.Passed, r.Failed)
	}
	if r.Coverage != 75.0 {
		t.Errorf("Go coverage = %v, want 75.0", r.Coverage)
	}
}

func TestParseTestOutput_VitestSummary(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `✓ src/foo.test.js (2)
✓ src/bar.test.js
Tests  3 passed (2) | 1 failed (1)
`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 3 || r.Failed != 1 {
		t.Errorf("Vitest: passed=%d failed=%d, want 3/1", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_MochaSummary(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := `  Array
    #indexOf()
      ✓ should return -1 when the value is not present

  3 passing (12ms)
  1 failing

  1) Array #indexOf() should return -1 when the value is not present:`
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 3 || r.Failed != 1 {
		t.Errorf("Mocha: passed=%d failed=%d, want 3/1", r.Passed, r.Failed)
	}
}

func TestParseTestOutput_EmptyNoError(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	r := stage.parseTestOutput("", nil)
	if r.Passed != 1 || r.Total != 1 || r.Failed != 0 {
		t.Errorf("Empty no-error: passed=%d total=%d failed=%d, want 1/1/0", r.Passed, r.Total, r.Failed)
	}
}

func TestParseTestOutput_WithExecError(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	r := stage.parseTestOutput("anything", os.ErrNotExist)
	if r.Failed != 1 || r.Total != 1 {
		t.Errorf("With error: failed=%d total=%d, want 1/1", r.Failed, r.Total)
	}
}

func TestParseTestOutput_WindowsMissingRunnerSkips(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	output := "'vitest' is not recognized as an internal or external command,\r\noperable program or batch file."
	r := stage.parseTestOutput(output, os.ErrNotExist)
	if r.Failed != 0 || r.Total != 0 || r.Passed != 0 {
		t.Errorf("Windows missing runner: passed=%d failed=%d total=%d, want 0/0/0", r.Passed, r.Failed, r.Total)
	}
	if !strings.Contains(r.Output, "[skipped]") {
		t.Errorf("Windows missing runner output = %q, want skipped marker", r.Output)
	}
}

func TestParseTestOutput_UnrecognizedFormatDefaultsToPass(t *testing.T) {
	stage := newTestStageWithDefaultConfig()
	out := "some custom test runner output\nlooks fine\n"
	r := stage.parseTestOutput(out, nil)
	if r.Passed != 1 || r.Total != 1 {
		t.Errorf("Unrecognized: passed=%d total=%d, want 1/1 (default-pass)", r.Passed, r.Total)
	}
}

// --- hasCommand (smoke test) ---

func TestHasCommand_KnownBinary(t *testing.T) {
	// go itself is virtually always on PATH when running tests
	if !hasCommand("go") {
		t.Error("hasCommand(go) = false; expected true on a system running go test")
	}
}

func TestHasCommand_UnknownBinary(t *testing.T) {
	if hasCommand("definitely_not_a_real_binary_xyz_123") {
		t.Error("hasCommand(unknown) = true; want false")
	}
}

func TestHasCommand_Empty(t *testing.T) {
	if hasCommand("") {
		t.Error("hasCommand('') = true; want false")
	}
}
