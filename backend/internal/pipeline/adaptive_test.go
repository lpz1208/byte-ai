package pipeline

import (
	"strings"
	"testing"
)

// --- AssessComplexity ---

func TestAssessComplexity_FromData(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"trivial", ComplexityTrivial},
		{"simple", ComplexitySimple},
		{"normal", ComplexityNormal},
		{"complex", ComplexityComplex},
		{"analysis", ComplexityAnalysis},
	}
	for _, tc := range cases {
		out := &StageOutput{Data: map[string]interface{}{"complexity": tc.input}}
		if got := AssessComplexity(out); got != tc.want {
			t.Errorf("AssessComplexity(complexity=%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestAssessComplexity_MissingKeyFallsBackNormal(t *testing.T) {
	out := &StageOutput{Data: map[string]interface{}{}}
	if got := AssessComplexity(out); got != ComplexityNormal {
		t.Errorf("AssessComplexity with missing key = %q, want %q", got, ComplexityNormal)
	}
	// Also nil Data
	if got := AssessComplexity(&StageOutput{}); got != ComplexityNormal {
		t.Errorf("AssessComplexity with nil Data = %q, want %q", got, ComplexityNormal)
	}
	// Also nil result
	if got := AssessComplexity(nil); got != ComplexityNormal {
		t.Errorf("AssessComplexity(nil) = %q, want %q", got, ComplexityNormal)
	}
}

func TestAssessComplexity_InvalidValueFallsBackNormal(t *testing.T) {
	// Unknown string → normal
	out := &StageOutput{Data: map[string]interface{}{"complexity": "invalid"}}
	if got := AssessComplexity(out); got != ComplexityNormal {
		t.Errorf("AssessComplexity(invalid) = %q, want %q", got, ComplexityNormal)
	}
	// Wrong type → normal
	out = &StageOutput{Data: map[string]interface{}{"complexity": 42}}
	if got := AssessComplexity(out); got != ComplexityNormal {
		t.Errorf("AssessComplexity(int) = %q, want %q", got, ComplexityNormal)
	}
}

// --- GetActiveStagesFromSkills ---

func TestGetActiveStagesFromSkills_NilRegistryFallback(t *testing.T) {
	// With nil registry we should get the hardcoded fallback list (>= 1 stage).
	stages := GetActiveStagesFromSkills(nil, ComplexityNormal)
	if len(stages) == 0 {
		t.Fatal("expected non-empty stage list for normal complexity with nil registry")
	}
}

func TestGetActiveStagesFromSkills_TrivialExcludesDesign(t *testing.T) {
	stages := GetActiveStagesFromSkills(nil, ComplexityTrivial)
	for _, s := range stages {
		if s == "design" {
			t.Errorf("trivial should not include design stage; got %v", stages)
		}
		if s == "coordinate" {
			t.Errorf("trivial should not include coordinate stage; got %v", stages)
		}
	}
}

func TestGetActiveStagesFromSkills_AnalysisOnlyClarify(t *testing.T) {
	stages := GetActiveStagesFromSkills(nil, ComplexityAnalysis)
	// analysis mode should only contain clarify + knowledge (read-only flow).
	allowed := map[string]bool{"clarify": true, "knowledge": true}
	for _, s := range stages {
		if !allowed[s] {
			t.Errorf("analysis mode unexpectedly included stage %q (full list: %v)", s, stages)
		}
	}
	// Clarify must be present
	hasClarify := false
	for _, s := range stages {
		if s == "clarify" {
			hasClarify = true
			break
		}
	}
	if !hasClarify {
		t.Errorf("analysis mode should include clarify; got %v", stages)
	}
}

func TestGetActiveStagesFromSkills_ComplexIncludesAll(t *testing.T) {
	all := RegisteredStageNamesSorted(nil)
	stages := GetActiveStagesFromSkills(nil, ComplexityComplex)
	if len(stages) != len(all) {
		t.Errorf("complex: got %d stages, want all %d (%v)", len(stages), len(all), all)
	}
}

// TestGetActiveStages delegates ensures the public wrapper still works.
func TestGetActiveStages(t *testing.T) {
	stages := GetActiveStages(ComplexityNormal)
	if len(stages) == 0 {
		t.Fatal("GetActiveStages(Normal) returned empty list")
	}
	// should be slash-free and printable
	if strings.Contains(strings.Join(stages, ","), "\\") {
		t.Errorf("stage names should not contain backslashes: %v", stages)
	}
}
