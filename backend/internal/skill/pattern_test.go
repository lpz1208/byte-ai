package skill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPatternSkillsAndMatch(t *testing.T) {
	dir := t.TempDir()
	patternDir := filepath.Join(dir, "patterns")
	if err := os.MkdirAll(patternDir, 0755); err != nil {
		t.Fatal(err)
	}
	body := []byte(`name: add_field
label: Add Field
description: Add a field across stack
keywords:
  - field
  - 字段
generation_policy: propagate across callsites
testing_policy: lint and test
`)
	if err := os.WriteFile(filepath.Join(patternDir, "add-field.yaml"), body, 0644); err != nil {
		t.Fatal(err)
	}
	reg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	matches := reg.MatchPatterns("给文章新增 cover image field", "")
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	if ctx := PatternContext(matches); ctx == "" {
		t.Fatal("expected pattern context")
	}
}
