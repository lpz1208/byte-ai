package pipeline

import "testing"

// --- isReadOnlyAnalysisTask (fall-back heuristic) ---

func TestIsReadOnlyAnalysisTask_AmbiguousNounsNotMatched(t *testing.T) {
	// Words like "总结/分析/报告/说明" must NOT trigger the heuristic because
	// they appear in implementation requests too. The LLM should classify
	// these — the heuristic is only a conservative fallback.
	cases := []string{
		"生成一个md文档总结该项目",
		"做一份项目分析报告",
		"创建一个README说明项目结构",
		"生成项目总结",
		"分析一下需要写哪些文件",  // ambiguous, but if heuristic fires wrongly → loss
	}
	for _, in := range cases {
		if isReadOnlyAnalysisTask(in) {
			t.Errorf("isReadOnlyAnalysisTask(%q) = true; heuristic should not fire on ambiguous nouns", in)
		}
	}
}

func TestIsReadOnlyAnalysisTask_ConservativePhrasesMatched(t *testing.T) {
	cases := []string{
		"解释一下项目架构",
		"介绍下这个模块",
		"梳理一下业务流程",
		"理解一下代码逻辑",
		"overview only of the system",
	}
	for _, in := range cases {
		if !isReadOnlyAnalysisTask(in) {
			t.Errorf("isReadOnlyAnalysisTask(%q) = false; want true", in)
		}
	}
}

func TestIsReadOnlyAnalysisTask_NegativeCases(t *testing.T) {
	cases := []string{
		"",
		"在用户表加一个 avatar 字段",
		"实现登录功能",
		"修复 bug",
		"总结",  // bare noun — too ambiguous, heuristic must not fire
		"分析",  // bare noun — too ambiguous
	}
	for _, in := range cases {
		if isReadOnlyAnalysisTask(in) {
			t.Errorf("isReadOnlyAnalysisTask(%q) = true; want false", in)
		}
	}
}

// --- parseClarification respects LLM signals ---

func TestParseClarification_LLMExplicitReadOnlyIsTrusted(t *testing.T) {
	// LLM says read_only=true with the ambiguous "总结" in user_story.
	// Heuristic must not override.
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "总结这个项目",
		"complexity": "analysis",
		"task_type": "analysis",
		"read_only": true
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); !got {
		t.Errorf("LLM said read_only=true but parseClarification returned false; user_story should not cause override")
	}
	if got, _ := data["task_type"].(string); got != "analysis" {
		t.Errorf("task_type = %q, want analysis", got)
	}
}

func TestParseClarification_LLMExplicitImplementIsTrusted(t *testing.T) {
	// Regression case: LLM says read_only=false / task_type=implementation
	// for "生成一个 md 文档总结该项目". Heuristic must NOT override even
	// though "总结" appears in user_story.
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "作为一个新成员，我想要生成一份 markdown 文档总结该项目，以便快速上手",
		"complexity": "simple",
		"task_type": "implementation",
		"read_only": false
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); got {
		t.Errorf("LLM said read_only=false but parseClarification returned true; this is the bug user hit")
	}
	if got, _ := data["task_type"].(string); got != "implementation" {
		t.Errorf("task_type = %q, want implementation", got)
	}
	if got, _ := data["complexity"].(string); got != "simple" {
		t.Errorf("complexity = %q, want simple (LLM signal preserved)", got)
	}
}

func TestParseClarification_LLMNoSignalFallsBackToHeuristic(t *testing.T) {
	// LLM gave neither read_only nor task_type → heuristic kicks in.
	// Conservative heuristic should NOT fire on bare "总结" noun.
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "生成项目总结 md",
		"complexity": "normal"
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); got {
		t.Errorf("heuristic should not fire on ambiguous noun '总结' when LLM gave no signal")
	}
}

func TestParseClarification_LLMNoSignalHeuristicFiresOnUnambiguousPhrase(t *testing.T) {
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "解释一下项目架构",
		"complexity": "normal"
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); !got {
		t.Errorf("heuristic should fire on '解释一下' when LLM gave no signal")
	}
	if got, _ := data["complexity"].(string); got != ComplexityAnalysis {
		t.Errorf("complexity = %q, want %s", got, ComplexityAnalysis)
	}
}

// --- fallbackClarification path ---

func TestFallbackClarification_NotMisclassifiedByAmbiguousNoun(t *testing.T) {
	stage := &ClarifyStage{}
	data := stage.fallbackClarification("生成一个md文档总结该项目", "")
	if got, _ := data["read_only"].(bool); got {
		t.Errorf("fallback misclassified '生成...总结' as read-only; want implementation")
	}
	if got, _ := data["task_type"].(string); got != "implementation" {
		t.Errorf("task_type = %q, want implementation", got)
	}
}

// --- signalsFileProduction safety net ---

func TestSignalsFileProduction_DetectsActionVerbPlusFileNoun(t *testing.T) {
	cases := []struct {
		story string
		want  bool
	}{
		{"生成一个md文档总结该项目", true},
		{"生成一份项目总结", false},  // no file noun ("总结" alone is ambiguous)
		{"生成一份项目总结 md", true},
		{"创建一个 README 说明项目结构", true},
		{"写一份项目分析报告", true},
		{"做一份总结文档", true},
		{"解释这个项目的架构", false},  // no action+file
		{"分析代码质量", false},      // no file noun
		{"介绍主要模块", false},      // no file noun
	}
	for _, tc := range cases {
		if got := signalsFileProduction(tc.story, nil); got != tc.want {
			t.Errorf("signalsFileProduction(%q) = %v, want %v", tc.story, got, tc.want)
		}
	}
}

func TestSignalsFileProduction_UsesAcceptanceCriteria(t *testing.T) {
	// User story has no file noun, but acceptance_criteria does.
	story := "总结项目"
	ac := []string{"在项目根目录生成一个 overview.md 文件"}
	if !signalsFileProduction(story, ac) {
		t.Errorf("signalsFileProduction should fire when file signal is in acceptance_criteria")
	}
}

// --- Safety net override in parseClarification ---

func TestParseClarification_SafetyNetOverridesSelfContradictingLLM(t *testing.T) {
	// Regression for the user's exact bug: LLM marked read_only=true /
	// task_type=analysis for "生成一个 md 文档总结该项目". The user_story
	// itself contains the action+file signal; safety net must override.
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "作为一个项目相关人员，我想要一份 Markdown 格式的项目总结文档，以便快速了解项目的整体架构、功能模块和技术栈。",
		"acceptance_criteria": ["生成一个 md 文档总结该项目", "文档包含项目架构、功能模块、技术栈"],
		"complexity": "analysis",
		"task_type": "analysis",
		"read_only": true
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); got {
		t.Errorf("safety net failed: read_only=true for a file-production request")
	}
	if got, _ := data["task_type"].(string); got != "implementation" {
		t.Errorf("task_type = %q, want implementation", got)
	}
	if got, _ := data["complexity"].(string); got == "analysis" {
		t.Errorf("complexity should not be analysis after safety net override; got %q", got)
	}
}

func TestParseClarification_SafetyNetDoesNotFireOnGenuineAnalysis(t *testing.T) {
	// Genuine analysis request — no file noun. Safety net must NOT fire.
	stage := &ClarifyStage{}
	raw := `{
		"user_story": "解释这个项目的架构和主要模块",
		"acceptance_criteria": ["在对话中用文字解释项目结构"],
		"complexity": "analysis",
		"task_type": "analysis",
		"read_only": true
	}`
	data, err := stage.parseClarification(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := data["read_only"].(bool); !got {
		t.Errorf("safety net wrongly fired on genuine analysis request")
	}
}
