package pipeline

import (
	"reflect"
	"testing"
)

// --- ReorderStagesByCanonical ---

func TestReorderStagesByCanonical_AlphabeticalInputRestored(t *testing.T) {
	// Regression: the failed pipeline f351c7df had its active_stages persisted
	// in alphabetical order. Reorder must restore canonical YAML order.
	alphabetical := []string{
		"clarify", "coordinate", "deploy", "design", "develop",
		"generate", "knowledge", "locate", "plan", "review", "test",
	}
	got := ReorderStagesByCanonical(alphabetical)
	want := []string{
		"coordinate", "clarify", "design", "plan", "locate",
		"generate", "develop", "test", "review", "deploy", "knowledge",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("alphabetical → canonical reorder failed\n got: %v\nwant: %v", got, want)
	}
}

func TestReorderStagesByCanonical_InputNotMutated(t *testing.T) {
	in := []string{"generate", "clarify", "plan"}
	cp := append([]string(nil), in...)
	_ = ReorderStagesByCanonical(in)
	if !reflect.DeepEqual(in, cp) {
		t.Errorf("input slice mutated: got %v, want %v", in, cp)
	}
}

func TestReorderStagesByCanonical_SubsetPreserved(t *testing.T) {
	in := []string{"generate", "plan"}
	got := ReorderStagesByCanonical(in)
	want := []string{"plan", "generate"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("subset reorder failed: got %v, want %v", got, want)
	}
}

func TestReorderStagesByCanonical_UnknownStagesAppendAtEnd(t *testing.T) {
	in := []string{"generate", "weird-stage", "clarify", "another"}
	got := ReorderStagesByCanonical(in)
	// known stages first in canonical order; unknowns at the end alphabetically.
	if got[0] != "clarify" || got[1] != "generate" {
		t.Errorf("known stages not in canonical order: %v", got)
	}
	if len(got) != 4 {
		t.Errorf("expected 4 entries, got %d (%v)", len(got), got)
	}
}

func TestReorderStagesByCanonical_EmptyAndNil(t *testing.T) {
	if got := ReorderStagesByCanonical(nil); got != nil {
		t.Errorf("nil input should return nil, got %v", got)
	}
	if got := ReorderStagesByCanonical([]string{}); got != nil {
		t.Errorf("empty input should return nil, got %v", got)
	}
}

// --- ReorderStagesByRegistry ---

func TestReorderStagesByRegistry_NilRegistryFallsBackToCanonical(t *testing.T) {
	in := []string{"generate", "clarify"}
	got := ReorderStagesByRegistry(in, nil)
	want := []string{"clarify", "generate"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nil registry fallback failed: got %v, want %v", got, want)
	}
}

func TestReorderStagesByRegistry_DropsMissingKeepsExtra(t *testing.T) {
	// Without a real registry, this just exercises the canonical-fallback path.
	// A stage in `names` not in stageOrderMap should be appended at the end.
	in := []string{"generate", "weird-stage", "clarify"}
	got := ReorderStagesByRegistry(in, nil)
	if got[0] != "clarify" || got[1] != "generate" || got[2] != "weird-stage" {
		t.Errorf("expected [clarify, generate, weird-stage], got %v", got)
	}
}

// --- EqualStringSlices ---

func TestEqualStringSlices(t *testing.T) {
	cases := []struct {
		a, b []string
		want bool
	}{
		{nil, nil, true},
		{[]string{}, []string{}, true},
		{nil, []string{}, true},
		{[]string{"a"}, []string{"a"}, true},
		{[]string{"a", "b"}, []string{"a", "b"}, true},
		{[]string{"a", "b"}, []string{"b", "a"}, false}, // order matters
		{[]string{"a"}, []string{"b"}, false},
		{[]string{"a"}, []string{"a", "b"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
	}
	for _, tc := range cases {
		if got := EqualStringSlices(tc.a, tc.b); got != tc.want {
			t.Errorf("EqualStringSlices(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// --- NewPipelineState uses canonical order ---

func TestNewPipelineState_ActiveStagesInCanonicalOrder(t *testing.T) {
	state := NewPipelineState("test", "")
	got := state.ActiveStages
	if len(got) == 0 {
		t.Fatal("expected non-empty ActiveStages")
	}
	// First stage must be "coordinate" (order=10), NOT "clarify" (alphabetical).
	if got[0] != "coordinate" {
		t.Errorf("ActiveStages[0] = %q, want %q (canonical order; full: %v)",
			got[0], "coordinate", got)
	}
	// All entries should be in canonical order — verify by reordering and comparing.
	reordered := ReorderStagesByCanonical(got)
	if !reflect.DeepEqual(got, reordered) {
		t.Errorf("ActiveStages not in canonical order\n got: %v\nwant: %v", got, reordered)
	}
}

// --- End-to-end regression: the exact alphabetical list from the failed run ---

func TestRegression_F351c7df_ActiveStagesReordered(t *testing.T) {
	// This is the literal active_stages value stored in the SQLite row for
	// pipeline f351c7df-844d-4dd7-a03f-9499d5a1fe74, which failed at generate
	// because the alphabetically-ordered list caused deploy to execute before
	// plan/locate/generate.
	alphabeticalFromDB := []string{
		"clarify", "coordinate", "deploy", "design", "develop",
		"generate", "knowledge", "locate", "plan", "review", "test",
	}
	got := ReorderStagesByCanonical(alphabeticalFromDB)
	// Expected canonical YAML order (coordinate=10 ... knowledge=110).
	want := []string{
		"coordinate", "clarify", "design", "plan", "locate",
		"generate", "develop", "test", "review", "deploy", "knowledge",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("regression: f351c7df active_stages not normalized\n got: %v\nwant: %v", got, want)
	}
	// In particular, deploy must come AFTER generate (the original failure
	// cause: deploy ran before generate because 'd' < 'g').
	deployIdx := indexOf(got, "deploy")
	generateIdx := indexOf(got, "generate")
	if deployIdx <= generateIdx {
		t.Errorf("deploy (idx=%d) must come after generate (idx=%d) in canonical order", deployIdx, generateIdx)
	}
}

func indexOf(s []string, target string) int {
	for i, v := range s {
		if v == target {
			return i
		}
	}
	return -1
}
