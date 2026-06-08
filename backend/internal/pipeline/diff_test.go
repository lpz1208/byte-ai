package pipeline

import (
	"strings"
	"testing"
)

// helper compares two slices of strings for exact equality.
func assertStringsEqual(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d, len(want)=%d\ngot:  %q\nwant: %q", len(got), len(want), got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseUnifiedDiffGitFormat(t *testing.T) {
	diff := "diff --git a/foo.txt b/foo.txt\n--- a/foo.txt\n+++ b/foo.txt\n@@ -1,3 +1,4 @@\n context\n-old\n+new\n+added\n context"
	hunks := ParseUnifiedDiff(diff)

	if len(hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(hunks))
	}
	h := hunks[0]

	if h.FileName != "foo.txt" {
		t.Errorf("FileName = %q, want %q", h.FileName, "foo.txt")
	}
	if h.OldStart != 1 {
		t.Errorf("OldStart = %d, want %d", h.OldStart, 1)
	}
	if h.NewStart != 1 {
		t.Errorf("NewStart = %d, want %d", h.NewStart, 1)
	}

	expectedKinds := []DiffLineKind{DiffContext, DiffRemove, DiffAdd, DiffAdd, DiffContext}
	expectedContents := []string{"context", "old", "new", "added", "context"}

	if len(h.Lines) != len(expectedKinds) {
		t.Fatalf("expected %d lines, got %d", len(expectedKinds), len(h.Lines))
	}
	for i, line := range h.Lines {
		if line.Kind != expectedKinds[i] {
			t.Errorf("line %d: Kind = %v, want %v", i, line.Kind, expectedKinds[i])
		}
		if line.Content != expectedContents[i] {
			t.Errorf("line %d: Content = %q, want %q", i, line.Content, expectedContents[i])
		}
	}
}

func TestParseUnifiedDiffBasic(t *testing.T) {
	diff := "--- a/file.go\n+++ b/file.go\n@@ -5,3 +5,4 @@\n line1\n-line2\n+line2a\n+line2b\n line3"
	hunks := ParseUnifiedDiff(diff)

	if len(hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(hunks))
	}
	h := hunks[0]

	if h.FileName != "file.go" {
		t.Errorf("FileName = %q, want %q", h.FileName, "file.go")
	}
	if h.OldStart != 5 {
		t.Errorf("OldStart = %d, want %d", h.OldStart, 5)
	}
	if h.NewStart != 5 {
		t.Errorf("NewStart = %d, want %d", h.NewStart, 5)
	}

	expectedKinds := []DiffLineKind{DiffContext, DiffRemove, DiffAdd, DiffAdd, DiffContext}
	expectedContents := []string{"line1", "line2", "line2a", "line2b", "line3"}

	if len(h.Lines) != len(expectedKinds) {
		t.Fatalf("expected %d lines, got %d", len(expectedKinds), len(h.Lines))
	}
	for i, line := range h.Lines {
		if line.Kind != expectedKinds[i] {
			t.Errorf("line %d: Kind = %v, want %v", i, line.Kind, expectedKinds[i])
		}
		if line.Content != expectedContents[i] {
			t.Errorf("line %d: Content = %q, want %q", i, line.Content, expectedContents[i])
		}
	}
}

func TestParseUnifiedDiffEmpty(t *testing.T) {
	hunks := ParseUnifiedDiff("")
	if len(hunks) != 0 {
		t.Fatalf("expected 0 hunks for empty input, got %d", len(hunks))
	}
}

func TestParseUnifiedDiffMultipleFiles(t *testing.T) {
	diff := strings.Join([]string{
		"diff --git a/alpha.txt b/alpha.txt",
		"--- a/alpha.txt",
		"+++ b/alpha.txt",
		"@@ -1,2 +1,2 @@",
		" hello",
		"-world",
		"+earth",
		"diff --git a/beta.txt b/beta.txt",
		"--- a/beta.txt",
		"+++ b/beta.txt",
		"@@ -10,1 +10,2 @@",
		" keep",
		"+inserted",
	}, "\n")

	hunks := ParseUnifiedDiff(diff)

	if len(hunks) != 2 {
		t.Fatalf("expected 2 hunks, got %d", len(hunks))
	}

	if hunks[0].FileName != "alpha.txt" {
		t.Errorf("hunk 0 FileName = %q, want %q", hunks[0].FileName, "alpha.txt")
	}
	if hunks[0].OldStart != 1 {
		t.Errorf("hunk 0 OldStart = %d, want 1", hunks[0].OldStart)
	}
	if len(hunks[0].Lines) != 3 {
		t.Errorf("hunk 0: expected 3 lines, got %d", len(hunks[0].Lines))
	}

	if hunks[1].FileName != "beta.txt" {
		t.Errorf("hunk 1 FileName = %q, want %q", hunks[1].FileName, "beta.txt")
	}
	if hunks[1].OldStart != 10 {
		t.Errorf("hunk 1 OldStart = %d, want 10", hunks[1].OldStart)
	}
	if len(hunks[1].Lines) != 2 {
		t.Errorf("hunk 1: expected 2 lines, got %d", len(hunks[1].Lines))
	}
}

func TestApplyDiffAddsLines(t *testing.T) {
	original := "line1\nline2\nline3"

	hunks := []DiffHunk{
		{
			FileName: "test.txt",
			OldStart: 2,
			NewStart: 2,
			Lines: []DiffLine{
				{Kind: DiffContext, Content: "line2"},
				{Kind: DiffAdd, Content: "inserted"},
				{Kind: DiffContext, Content: "line3"},
			},
		},
	}

	result, err := ApplyDiff(original, hunks)
	if err != nil {
		t.Fatalf("ApplyDiff returned error: %v", err)
	}

	expected := []string{"line1", "line2", "inserted", "line3"}
	got := strings.Split(result, "\n")
	assertStringsEqual(t, got, expected)
}

func TestApplyDiffRemovesLines(t *testing.T) {
	original := "line1\nline2\nline3\nline4"

	hunks := []DiffHunk{
		{
			FileName: "test.txt",
			OldStart: 2,
			NewStart: 2,
			Lines: []DiffLine{
				{Kind: DiffContext, Content: "line2"},
				{Kind: DiffRemove, Content: "line3"},
				{Kind: DiffContext, Content: "line4"},
			},
		},
	}

	result, err := ApplyDiff(original, hunks)
	if err != nil {
		t.Fatalf("ApplyDiff returned error: %v", err)
	}

	expected := []string{"line1", "line2", "line4"}
	got := strings.Split(result, "\n")
	assertStringsEqual(t, got, expected)
}

func TestApplyDiffMixedChanges(t *testing.T) {
	original := "aaa\nbbb\nccc\nddd\neee"

	hunks := []DiffHunk{
		{
			FileName: "test.txt",
			OldStart: 1,
			NewStart: 1,
			Lines: []DiffLine{
				{Kind: DiffContext, Content: "aaa"},
				{Kind: DiffRemove, Content: "bbb"},
				{Kind: DiffAdd, Content: "BBB"},
				{Kind: DiffAdd, Content: "BBB2"},
				{Kind: DiffContext, Content: "ccc"},
				{Kind: DiffRemove, Content: "ddd"},
				{Kind: DiffAdd, Content: "DDD"},
				{Kind: DiffContext, Content: "eee"},
			},
		},
	}

	result, err := ApplyDiff(original, hunks)
	if err != nil {
		t.Fatalf("ApplyDiff returned error: %v", err)
	}

	expected := []string{"aaa", "BBB", "BBB2", "ccc", "DDD", "eee"}
	got := strings.Split(result, "\n")
	assertStringsEqual(t, got, expected)
}

func TestApplyDiffMultipleHunks(t *testing.T) {
	original := strings.Join([]string{
		"line1",
		"line2",
		"line3",
		"line4",
		"line5",
		"line6",
		"line7",
		"line8",
	}, "\n")

	hunks := []DiffHunk{
		{
			FileName: "test.txt",
			OldStart: 2,
			NewStart: 2,
			Lines: []DiffLine{
				{Kind: DiffContext, Content: "line2"},
				{Kind: DiffRemove, Content: "line3"},
				{Kind: DiffAdd, Content: "LINE3"},
				{Kind: DiffContext, Content: "line4"},
			},
		},
		{
			FileName: "test.txt",
			OldStart: 6,
			NewStart: 6,
			Lines: []DiffLine{
				{Kind: DiffContext, Content: "line6"},
				{Kind: DiffRemove, Content: "line7"},
				{Kind: DiffAdd, Content: "LINE7"},
				{Kind: DiffContext, Content: "line8"},
			},
		},
	}

	result, err := ApplyDiff(original, hunks)
	if err != nil {
		t.Fatalf("ApplyDiff returned error: %v", err)
	}

	expected := []string{"line1", "line2", "LINE3", "line4", "line5", "line6", "LINE7", "line8"}
	got := strings.Split(result, "\n")
	assertStringsEqual(t, got, expected)
}

func TestIsDiffContent(t *testing.T) {
	diffInput := "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1,3 +1,4 @@\n package main"
	if !isDiffContent(diffInput) {
		t.Error("expected isDiffContent to return true for diff text")
	}

	plainInput := "Hello, this is just a regular file content.\nNo diff markers here."
	if isDiffContent(plainInput) {
		t.Error("expected isDiffContent to return false for plain text")
	}
}
