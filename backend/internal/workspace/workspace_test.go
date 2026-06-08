package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// helper: create a workspace from a temp dir
func newTestWorkspace(t *testing.T) *Workspace {
	t.Helper()
	dir := t.TempDir()
	w, err := New(dir)
	if err != nil {
		t.Fatalf("New(%s): %v", dir, err)
	}
	return w
}

// helper: write a file into the workspace (bypassing SafePath for setup)
func mustWrite(t *testing.T, w *Workspace, relPath, content string) {
	t.Helper()
	if err := w.WriteFile(relPath, []byte(content)); err != nil {
		t.Fatalf("WriteFile(%s): %v", relPath, err)
	}
}

// --- Construction ---

func TestNewValidatesPath(t *testing.T) {
	t.Run("rejects non-existent path", func(t *testing.T) {
		_, err := New("/no/such/directory/ever")
		if err == nil {
			t.Fatal("expected error for non-existent path")
		}
	})

	t.Run("rejects file as root", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file.txt")
		if err := os.WriteFile(f, []byte("hi"), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := New(f)
		if err == nil {
			t.Fatal("expected error when root is a file")
		}
	})

	t.Run("accepts valid directory", func(t *testing.T) {
		w := newTestWorkspace(t)
		if w.Root() == "" {
			t.Fatal("root should not be empty")
		}
		if _, err := os.Stat(w.Root()); err != nil {
			t.Fatalf("root should exist: %v", err)
		}
	})
}

func TestNewResolvesSymlinks(t *testing.T) {
	// Create a real dir, then a symlink to it
	realDir := t.TempDir()
	linkDir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	w, err := New(linkDir)
	if err != nil {
		t.Fatalf("New(symlink): %v", err)
	}
	// Root should be the resolved (real) path, not the symlink
	if w.Root() == linkDir {
		t.Errorf("expected root to be resolved, got %s", w.Root())
	}
}

func TestNewWithIgnore(t *testing.T) {
	w, err := NewWithIgnore(t.TempDir(), []string{"custom_skip"})
	if err != nil {
		t.Fatal(err)
	}
	if !w.ignore["custom_skip"] {
		t.Error("expected custom_skip in ignore map")
	}
}

// --- SafePath ---

func TestSafePathBasic(t *testing.T) {
	w := newTestWorkspace(t)

	tests := []struct {
		input string
		want  string
	}{
		{"foo.txt", "foo.txt"},
		{"a/b/c.go", filepath.Join("a", "b", "c.go")},
		{".hidden", ".hidden"},
		{".super-individual/knowledge.md", filepath.Join(".super-individual", "knowledge.md")},
		{"server/models/article.js", filepath.Join("server", "models", "article.js")},
	}
	for _, tt := range tests {
		got, err := w.SafePath(tt.input)
		if err != nil {
			t.Errorf("SafePath(%q): unexpected error: %v", tt.input, err)
			continue
		}
		rel, _ := filepath.Rel(w.Root(), got)
		if rel != tt.want {
			t.Errorf("SafePath(%q) = %q, want relative %q", tt.input, rel, tt.want)
		}
	}
}

func TestSafePathRejectsTraversal(t *testing.T) {
	w := newTestWorkspace(t)

	tests := []string{
		"../etc/passwd",
		"../../..",
		"a/../../../etc/passwd",
		"..",
	}
	for _, input := range tests {
		_, err := w.SafePath(input)
		if err == nil {
			t.Errorf("SafePath(%q): expected error, got nil", input)
		}
	}
}

func TestSafePathNonExistentTarget(t *testing.T) {
	w := newTestWorkspace(t)
	// Should succeed even if the file doesn't exist yet
	got, err := w.SafePath("does/not/exist.txt")
	if err != nil {
		t.Fatalf("SafePath for non-existent target: %v", err)
	}
	if !strings.HasPrefix(got, w.Root()) {
		t.Errorf("path %q should be under root %q", got, w.Root())
	}
}

func TestSafePathDotPrefixedDir(t *testing.T) {
	w := newTestWorkspace(t)
	got, err := w.SafePath(".super-individual/runs/abc-123/report.md")
	if err != nil {
		t.Fatalf("SafePath(.super-individual/...): %v", err)
	}
	if !strings.HasPrefix(got, w.Root()) {
		t.Errorf("path %q should be under root", got)
	}
}

// --- ReadFile / WriteFile ---

func TestWriteAndReadFile(t *testing.T) {
	w := newTestWorkspace(t)
	content := "hello world\nline 2\n"
	mustWrite(t, w, "test.txt", content)

	result, err := w.ReadFile("test.txt")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if result.Content != content {
		t.Errorf("content = %q, want %q", result.Content, content)
	}
	if result.Size != int64(len(content)) {
		t.Errorf("size = %d, want %d", result.Size, len(content))
	}
}

func TestWriteFileCreatesParentDirs(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "a/b/c/deep.txt", "deep content")

	result, err := w.ReadFile("a/b/c/deep.txt")
	if err != nil {
		t.Fatalf("ReadFile(deep): %v", err)
	}
	if result.Content != "deep content" {
		t.Errorf("content = %q, want %q", result.Content, "deep content")
	}
}

func TestWriteFileAtomicNoTmpLeft(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "atomic.txt", "safe")
	// No .tmp file should exist
	if _, err := os.Stat(filepath.Join(w.Root(), "atomic.txt.tmp")); err == nil {
		t.Error(".tmp file should not remain after write")
	}
}

func TestReadFileBinaryDetection(t *testing.T) {
	w := newTestWorkspace(t)
	// Write binary content (contains null bytes)
	if err := w.WriteFile("binary.bin", []byte("hello\x00world")); err != nil {
		t.Fatal(err)
	}
	result, err := w.ReadFile("binary.bin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "[binary file]" {
		t.Errorf("binary content = %q, want [binary file]", result.Content)
	}
}

func TestReadFileNotFound(t *testing.T) {
	w := newTestWorkspace(t)
	_, err := w.ReadFile("nope.txt")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestReadFileTooLarge(t *testing.T) {
	w := newTestWorkspace(t)
	w.SetMaxSize(10) // tiny limit
	if err := w.WriteFile("big.txt", []byte(strings.Repeat("x", 100))); err != nil {
		t.Fatal(err)
	}
	_, err := w.ReadFile("big.txt")
	if err == nil {
		t.Fatal("expected error for oversized file")
	}
}

func TestReadFileDirectoryError(t *testing.T) {
	w := newTestWorkspace(t)
	if err := w.MkdirAll("mydir"); err != nil {
		t.Fatal(err)
	}
	_, err := w.ReadFile("mydir")
	if err == nil {
		t.Fatal("expected error when reading a directory")
	}
}

// --- ListFiles ---

func TestListFiles(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "a.txt", "a")
	mustWrite(t, w, "b/c.txt", "c")
	mustWrite(t, w, "d/e/f.txt", "f")

	files, err := w.ListFiles()
	if err != nil {
		t.Fatal(err)
	}
	// Should have at least 3 files and 2 dirs (b/, d/, d/e/)
	paths := make(map[string]bool)
	for _, f := range files {
		paths[f.Path] = true
	}
	for _, want := range []string{"a.txt", "b/c.txt", "d/e/f.txt"} {
		if !paths[want] {
			t.Errorf("missing file %q in listing", want)
		}
	}
}

func TestListFilesSkipsIgnored(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "keep.txt", "yes")
	mustWrite(t, w, "node_modules/pkg/index.js", "no")
	mustWrite(t, w, ".git/config", "no")

	files, err := w.ListFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.Contains(f.Path, "node_modules") || strings.Contains(f.Path, ".git") {
			t.Errorf("ignored path should be skipped: %s", f.Path)
		}
	}
}

// --- FileTree ---

func TestFileTree(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "z.txt", "1")
	mustWrite(t, w, "a.txt", "2")

	tree, err := w.FileTree()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(tree, "\n")
	// Should be sorted: a.txt before z.txt
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 lines, got %d", len(lines))
	}
	if lines[0] != "a.txt" {
		t.Errorf("first line = %q, want %q", lines[0], "a.txt")
	}
}

// --- Exists / Delete / MkdirAll ---

func TestExists(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "exists.txt", "yes")

	if !w.Exists("exists.txt") {
		t.Error("Exists should return true for existing file")
	}
	if w.Exists("nope.txt") {
		t.Error("Exists should return false for missing file")
	}
}

func TestDelete(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "del.txt", "bye")

	if err := w.Delete("del.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if w.Exists("del.txt") {
		t.Error("file should be deleted")
	}
}

func TestMkdirAll(t *testing.T) {
	w := newTestWorkspace(t)
	if err := w.MkdirAll(".super-individual/runs"); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if !w.Exists(".super-individual/runs") {
		t.Error("directory should exist")
	}
}

// --- ReadMultipleFiles ---

func TestReadMultipleFiles(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "a.txt", "aaa")
	mustWrite(t, w, "b.txt", "bbb")

	results := w.ReadMultipleFiles([]string{"a.txt", "b.txt", "missing.txt"}, 1024)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	if results[0].Content != "aaa" {
		t.Errorf("a.txt content = %q", results[0].Content)
	}
	if results[1].Content != "bbb" {
		t.Errorf("b.txt content = %q", results[1].Content)
	}
	if results[2].Error == "" {
		t.Error("missing.txt should have error")
	}
}

func TestReadMultipleFilesBudgetEnforcement(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "big.txt", strings.Repeat("x", 100))

	// Budget of 50 bytes — file is 100 bytes, should be skipped
	results := w.ReadMultipleFiles([]string{"big.txt"}, 50)
	if len(results) != 1 {
		t.Fatal("expected 1 result")
	}
	if results[0].Error == "" || !strings.Contains(results[0].Error, "budget") {
		t.Errorf("expected budget error, got %q", results[0].Error)
	}
}

// --- ReadFilesForContext ---

func TestReadFilesForContext(t *testing.T) {
	w := newTestWorkspace(t)
	mustWrite(t, w, "a.go", "package main")
	mustWrite(t, w, "b.ts", "const x = 1")
	mustWrite(t, w, "c.txt", "plain text")

	// Filter by .go extension only
	ctx, err := w.ReadFilesForContext([]string{".go"}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ctx, "a.go") {
		t.Error("should contain a.go")
	}
	if strings.Contains(ctx, "b.ts") {
		t.Error("should not contain b.ts (wrong extension)")
	}
	if strings.Contains(ctx, "c.txt") {
		t.Error("should not contain c.txt (wrong extension)")
	}
}

// --- PermissionChecker ---

func TestPermissionCheckerDefault(t *testing.T) {
	w := newTestWorkspace(t)
	c := w.PermissionChecker()
	if c == nil {
		t.Fatal("PermissionChecker should not return nil")
	}
	// Default checker allows everything
	rule := c.Evaluate("", "read")
	if rule.Action != ActionAllow {
		t.Errorf("default checker action = %q, want %q", rule.Action, ActionAllow)
	}
}
