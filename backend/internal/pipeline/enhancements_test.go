package pipeline

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/super-individual/backend/internal/workspace"
)

func TestTestStageDetectsMissingLintAndTestScripts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	stage := &TestStage{}
	if got := stage.detectLintCommand(dir); got != "" {
		t.Fatalf("detectLintCommand() = %q, want empty", got)
	}
	if got := stage.detectTestCommand(dir); got != "" {
		t.Fatalf("detectTestCommand() = %q, want empty", got)
	}
}

func TestDeployValidationBlocksFailedChecks(t *testing.T) {
	stage := &DeployStage{}
	if stage.validationPassed(map[string]interface{}{"lint_status": "passed", "test_status": "failed"}) {
		t.Fatal("deploy validation passed with failed tests")
	}
	if stage.validationPassed(map[string]interface{}{"lint_status": "failed", "test_status": "passed"}) {
		t.Fatal("deploy validation passed with failed lint")
	}
	if stage.validationPassed(map[string]interface{}{"lint_passed": true, "test_passed": true, "lint_blocked": true}) {
		t.Fatal("deploy validation passed with legacy lint blocked")
	}
	if !stage.validationPassed(map[string]interface{}{"lint_status": "passed", "test_status": "passed"}) {
		t.Fatal("deploy validation should pass")
	}
}

func TestDeployValidationAllowsSkippedChecksWithWarnings(t *testing.T) {
	stage := &DeployStage{}
	data := map[string]interface{}{"lint_status": "skipped", "test_status": "skipped"}
	if !stage.validationPassed(data) {
		t.Fatal("deploy validation should allow skipped checks")
	}
	warnings := stage.validationWarnings(data)
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want lint and test warnings", warnings)
	}
}

func TestPlanFallbackCreatesSubTaskWhenModelOmitsSubTasks(t *testing.T) {
	stage := &PlanStage{}
	data, err := stage.parsePlanOutput(`{"data_model":[],"api_endpoints":[],"frontend_components":[],"dependencies":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	data = stage.ensureConcretePlan(data, &StageInput{
		UserInput: "add article cover image",
		StageData: map[string]interface{}{
			"user_story":  "add article cover image",
			"description": "Add cover image support to article cards.",
		},
	}, "raw")

	tasks := ExtractSubTaskMaps(data)
	if len(tasks) != 1 {
		t.Fatalf("fallback tasks = %v, want one task", tasks)
	}
	if fallback, _ := data["fallback_plan"].(bool); !fallback {
		t.Fatal("expected fallback_plan marker")
	}
}

func TestPlanFallbackCreatesSubTaskAfterParseFailure(t *testing.T) {
	stage := &PlanStage{}
	data := stage.fallbackPlanData(&StageInput{
		UserInput: "fix login error",
		StageData: map[string]interface{}{
			"user_story": "fix login error",
		},
	}, "not json", nil)

	tasks := ExtractSubTaskMaps(data)
	if len(tasks) != 1 {
		t.Fatalf("fallback tasks = %v, want one task", tasks)
	}
	if got := tasks[0]["title"]; got != "fix login error" {
		t.Fatalf("fallback title = %v, want requirement", got)
	}
	if got := data["raw_plan"]; got != "not json" {
		t.Fatalf("raw_plan = %v, want raw response", got)
	}
}

func TestClarifyFallbackMarksReadOnlyAnalysis(t *testing.T) {
	// Use an unambiguous read-only query; the heuristic is now conservative
	// and intentionally does not fire on ambiguous nouns like "summarize".
	stage := &ClarifyStage{}
	data := stage.fallbackClarification("解释一下这个项目的架构", "")
	if got := data["complexity"]; got != ComplexityAnalysis {
		t.Fatalf("complexity = %v, want analysis", got)
	}
	if got := data["task_type"]; got != "analysis" {
		t.Fatalf("task_type = %v, want analysis", got)
	}
	if readOnly, _ := data["read_only"].(bool); !readOnly {
		t.Fatal("read_only should be true")
	}
}

func TestAnalysisComplexityUsesReadOnlyStages(t *testing.T) {
	stages := GetActiveStages(ComplexityAnalysis)
	want := []string{"clarify", "knowledge"}
	if len(stages) != len(want) {
		t.Fatalf("stages = %v, want %v", stages, want)
	}
	for i := range want {
		if stages[i] != want[i] {
			t.Fatalf("stages = %v, want %v", stages, want)
		}
	}
}

func TestKnowledgeRecallFindsSimilarEntry(t *testing.T) {
	ws := newTestWorkspace(t)
	if err := ws.MkdirAll(".super-individual"); err != nil {
		t.Fatal(err)
	}
	doc := "# Knowledge Entry\n\n**User Input**: add article cover image\n\n## Modified Files\n- `src/article.tsx`\n"
	if err := ws.WriteFile(".super-individual/knowledge.md", []byte(doc)); err != nil {
		t.Fatal(err)
	}
	hits := RecallKnowledge(ws, "article cover image field", 3)
	if len(hits) == 0 {
		t.Fatal("expected recall hit")
	}
	if hits[0].Score == 0 {
		t.Fatal("expected positive score")
	}
}

func TestCrossStackScannerFindsJSTSFacts(t *testing.T) {
	ws := newTestWorkspace(t)
	mustWrite(t, ws, "server/models/article.js", "module.exports = sequelize.define('Article', { title: DataTypes.STRING, coverImage: { type: DataTypes.STRING } })")
	mustWrite(t, ws, "server/routes/articles.js", "router.get('/articles', list); router.post('/articles', create); res.json({ article: item, ok: true })")
	mustWrite(t, ws, "client/src/api.ts", "export const getArticles = () => axios.get('/api/articles'); fetch('/api/tags')")
	mustWrite(t, ws, "client/src/Article.tsx", "interface Article { title: string; coverImage?: string } export function Card({ article }: any){ return <img src={article.coverImage} /> }")
	mustWrite(t, ws, "client/src/__tests__/fixtures.ts", "export const article = { title: 'Hello', coverImage: '' }")

	facts, err := NewCrossStackScanner(ws).Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.BackendModels) == 0 || len(facts.APIRoutes) == 0 || len(facts.FrontendAPICalls) == 0 {
		t.Fatalf("expected model/routes/calls, got %+v", facts)
	}
	if len(facts.TypeDefinitions) == 0 || len(facts.TestFixtures) == 0 {
		t.Fatalf("expected types and fixtures, got %+v", facts)
	}
}

func TestRunReportGenerated(t *testing.T) {
	ws := newTestWorkspace(t)
	state := NewPipelineState("add field", "")
	state.Status = StatusFailed
	state.CurrentStage = "test"
	state.StageOutputs["test"] = &StageOutput{
		Result: "failed",
		Data:   map[string]interface{}{"lint_passed": false},
		TestResults: &TestResults{
			Total: 1, Failed: 1,
		},
	}
	state.ReplayEvents = append(state.ReplayEvents, ReplayEvent{Stage: "generate", CreatedAt: time.Now(), ClearedStages: []string{"generate", "test"}})
	summary, err := WriteRunReport(ws, state, &MetricsRecord{PipelineID: state.ID, TotalTokens: 12})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Path == "" {
		t.Fatal("expected report path")
	}
	if _, err := ws.ReadFile(summary.Path); err != nil {
		t.Fatal(err)
	}
}

func TestClearOutputsFromStage(t *testing.T) {
	outputs := map[string]*StageOutput{
		"clarify":  {Result: "ok"},
		"plan":     {Result: "ok"},
		"generate": {Result: "ok"},
		"test":     {Result: "ok"},
	}
	cleared := ClearOutputsFromStage(outputs, []string{"clarify", "plan", "generate", "test"}, "generate")
	if len(cleared) != 2 {
		t.Fatalf("cleared = %v, want generate/test", cleared)
	}
	if _, ok := outputs["plan"]; !ok {
		t.Fatal("upstream output was removed")
	}
	if _, ok := outputs["generate"]; ok {
		t.Fatal("generate output was not removed")
	}
	if _, ok := outputs["test"]; ok {
		t.Fatal("test output was not removed")
	}
}

func newTestWorkspace(t *testing.T) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func mustWrite(t *testing.T, ws *workspace.Workspace, path, content string) {
	t.Helper()
	if err := ws.WriteFile(path, []byte(content)); err != nil {
		t.Fatal(err)
	}
}
