package skill

import (
	"path/filepath"
	"runtime"
	"sort"
	"testing"
)

// TestLoadRealSkillsAndComplexityFilter loads the actual backend/skills
// directory and verifies that:
//  1. StageNamesForComplexity("analysis") returns ONLY clarify + knowledge
//     (this is the regression that caused pipeline f351c7df to wrongly reach
//     the generate stage on a "总结项目" task).
//  2. StageNamesForComplexity("complex") returns the full chain (MVP req).
//  3. StageNamesForComplexity("trivial"/"simple") excludes coordinate + design.
//  4. StageNamesForComplexity("normal") excludes coordinate only.
//
// If this test fails, it means a skill YAML is missing the `complexities`
// field that drives the adaptive pipeline.
func TestLoadRealSkillsAndComplexityFilter(t *testing.T) {
	// Path from internal/skill/skill_test.go → backend/skills/
	_, thisFile, _, _ := runtime.Caller(0)
	skillsDir := filepath.Join(filepath.Dir(thisFile), "..", "..", "skills")

	reg, err := Load(skillsDir)
	if err != nil {
		t.Fatalf("Load(%q) failed: %v", skillsDir, err)
	}
	if reg == nil {
		t.Fatal("Load returned nil registry")
	}

	// Cross-check that all expected stage skills loaded.
	expectedStages := []string{
		"clarify", "coordinate", "design", "plan", "locate",
		"generate", "develop", "test", "review", "deploy", "knowledge",
	}
	for _, name := range expectedStages {
		if _, ok := reg.Get(name); !ok {
			t.Errorf("expected skill %q missing from registry", name)
		}
	}

	cases := []struct {
		complexity string
		mustHave   []string
		mustNot    []string
		desc       string
	}{
		{
			complexity: "analysis",
			mustHave:   []string{"clarify", "knowledge"},
			mustNot: []string{
				"coordinate", "design", "plan", "locate",
				"generate", "develop", "test", "review", "deploy",
			},
			desc: "analysis mode should be read-only (clarify + knowledge only)",
		},
		{
			complexity: "trivial",
			mustHave:   []string{"clarify", "develop", "deploy", "knowledge"},
			mustNot:    []string{"coordinate", "design"},
			desc:       "trivial mode excludes coordinate + design",
		},
		{
			complexity: "simple",
			mustHave:   []string{"clarify", "develop", "deploy", "knowledge"},
			mustNot:    []string{"coordinate", "design"},
			desc:       "simple mode excludes coordinate + design",
		},
		{
			complexity: "normal",
			mustHave: []string{
				"clarify", "design", "plan", "locate", "generate",
				"develop", "test", "review", "deploy", "knowledge",
			},
			mustNot: []string{"coordinate"},
			desc:    "normal mode excludes coordinate only",
		},
		{
			complexity: "complex",
			mustHave: []string{
				"clarify", "coordinate", "design", "plan", "locate",
				"generate", "develop", "test", "review", "deploy", "knowledge",
			},
			mustNot: nil,
			desc:    "complex mode runs the full chain (MVP requirement)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.complexity, func(t *testing.T) {
			got := reg.StageNamesForComplexity(tc.complexity)
			gotSet := make(map[string]bool, len(got))
			for _, s := range got {
				gotSet[s] = true
			}

			for _, want := range tc.mustHave {
				if !gotSet[want] {
					t.Errorf("%s: missing stage %q (got %v)", tc.desc, want, got)
				}
			}
			for _, unwanted := range tc.mustNot {
				if gotSet[unwanted] {
					t.Errorf("%s: stage %q should NOT be included (got %v)",
						tc.desc, unwanted, got)
				}
			}

			// Stages should also be in canonical order (by YAML `order`).
			sorted := append([]string(nil), got...)
			sort.Slice(sorted, func(i, j int) bool {
				si, _ := reg.Get(sorted[i])
				sj, _ := reg.Get(sorted[j])
				if si == nil || sj == nil {
					return sorted[i] < sorted[j]
				}
				return si.StageMeta.Order < sj.StageMeta.Order
			})
			for i := range got {
				if got[i] != sorted[i] {
					t.Errorf("%s: order mismatch\n got: %v\nwant: %v",
						tc.desc, got, sorted)
					break
				}
			}
		})
	}
}
