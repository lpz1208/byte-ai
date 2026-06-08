package pipeline

import (
	"context"
	"sort"
	"testing"
)

// uniqueName returns a test-unique stage name to avoid collisions with
// the ~11 stages registered by init() functions.
func uniqueName(suffix string) string {
	return "test_registry_" + suffix
}

// TestRegisterAndCreateStage registers a unique test stage factory, creates
// a stage via the registry, and verifies the returned stage Name matches.
func TestRegisterAndCreateStage(t *testing.T) {
	name := uniqueName("basic")
	RegisterStage(name, func(deps StageDeps) Stage {
		return &stubStage{name: name}
	})

	s, ok := CreateStage(name, StageDeps{})
	if !ok {
		t.Fatalf("CreateStage(%q) returned ok=false, want true", name)
	}
	if s.Name() != name {
		t.Fatalf("stage.Name() = %q, want %q", s.Name(), name)
	}
}

// TestCreateStageNotFound verifies that looking up an unregistered name
// returns (nil, false).
func TestCreateStageNotFound(t *testing.T) {
	s, ok := CreateStage("nonexistent_stage_xyz", StageDeps{})
	if ok {
		t.Fatal("CreateStage for unknown name returned ok=true, want false")
	}
	if s != nil {
		t.Fatal("CreateStage for unknown name returned non-nil Stage, want nil")
	}
}

// TestRegisteredStageNames verifies that the init()-registered stages are
// present and that the count is at least 10.
func TestRegisteredStageNames(t *testing.T) {
	names := RegisteredStageNames()
	if len(names) < 10 {
		t.Fatalf("len(RegisteredStageNames()) = %d, want >= 10", len(names))
	}

	has := func(list []string, target string) bool {
		for _, s := range list {
			if s == target {
				return true
			}
		}
		return false
	}
	if !has(names, "clarify") {
		t.Error("RegisteredStageNames() missing \"clarify\"")
	}
	if !has(names, "generate") {
		t.Error("RegisteredStageNames() missing \"generate\"")
	}
}

// TestRegisteredStageNamesSortedNilSkill verifies that when skills is nil
// the result is sorted alphabetically.
func TestRegisteredStageNamesSortedNilSkill(t *testing.T) {
	names := RegisteredStageNamesSorted(nil)
	if len(names) < 10 {
		t.Fatalf("len(RegisteredStageNamesSorted(nil)) = %d, want >= 10", len(names))
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("names are not sorted: %v", names)
	}
}

// TestRegisterDuplicateOverwrites verifies that registering the same name
// twice replaces the factory -- the second registration wins.
func TestRegisterDuplicateOverwrites(t *testing.T) {
	name := uniqueName("dup")
	RegisterStage(name, func(deps StageDeps) Stage {
		return &stubStage{name: "first"}
	})
	RegisterStage(name, func(deps StageDeps) Stage {
		return &stubStage{name: "second"}
	})

	s, ok := CreateStage(name, StageDeps{})
	if !ok {
		t.Fatalf("CreateStage(%q) returned ok=false, want true", name)
	}
	if s.Name() != "second" {
		t.Fatalf("after duplicate registration, stage.Name() = %q, want %q", s.Name(), "second")
	}
}

// stubStage is a minimal Stage implementation for testing.
type stubStage struct {
	name string
}

func (s *stubStage) Name() string                                        { return s.name }
func (s *stubStage) Type() StageType                                     { return StageType(s.name) }
func (s *stubStage) Process(_ context.Context, _ *StageInput) (*StageOutput, error) {
	return nil, nil
}
func (s *stubStage) HumanIntervention() *InterventionPoint { return nil }
