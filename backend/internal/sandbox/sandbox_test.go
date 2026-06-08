package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/super-individual/backend/internal/workspace"
)

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	templateDir := t.TempDir()
	sandboxDir := t.TempDir()
	m, err := New(templateDir, sandboxDir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m, templateDir
}

func TestManagerCreate(t *testing.T) {
	m, _ := newTestManager(t)
	ws, err := m.Create("pipeline-1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ws == nil {
		t.Fatal("workspace should not be nil")
	}
	if ws.Root() == "" {
		t.Fatal("root should not be empty")
	}
	// Directory should exist
	if _, err := os.Stat(ws.Root()); err != nil {
		t.Fatalf("sandbox dir should exist: %v", err)
	}
}

func TestManagerCreateIdempotent(t *testing.T) {
	m, _ := newTestManager(t)
	ws1, _ := m.Create("pipeline-same")
	ws2, _ := m.Create("pipeline-same")
	if ws1.Root() != ws2.Root() {
		t.Errorf("idempotent create should return same dir: %q vs %q", ws1.Root(), ws2.Root())
	}
}

func TestManagerCreateFrom(t *testing.T) {
	m, templateDir := newTestManager(t)
	// Pre-populate template with files
	if err := os.WriteFile(filepath.Join(templateDir, "hello.txt"), []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}

	ws, err := m.CreateFrom("pipeline-2", templateDir)
	if err != nil {
		t.Fatalf("CreateFrom: %v", err)
	}

	// The file should be copied into the sandbox
	result, err := ws.ReadFile("hello.txt")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if result.Content != "world" {
		t.Errorf("content = %q, want %q", result.Content, "world")
	}
}

func TestManagerGet(t *testing.T) {
	m, _ := newTestManager(t)
	ws, _ := m.Create("pipeline-3")

	got, err := m.Get("pipeline-3")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Root() != ws.Root() {
		t.Errorf("Get returned different workspace")
	}
}

func TestManagerGetNotFound(t *testing.T) {
	m, _ := newTestManager(t)
	_, err := m.Get("nonexistent")
	if err == nil {
		t.Fatal("expected error for nonexistent sandbox")
	}
}

func TestManagerRemove(t *testing.T) {
	m, _ := newTestManager(t)
	ws, _ := m.Create("pipeline-4")
	root := ws.Root()

	if err := m.Remove("pipeline-4"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(root); err == nil {
		t.Error("sandbox dir should be removed")
	}
}

func TestManagerExists(t *testing.T) {
	m, _ := newTestManager(t)
	if m.Exists("pipeline-5") {
		t.Error("should not exist before creation")
	}
	m.Create("pipeline-5")
	if !m.Exists("pipeline-5") {
		t.Error("should exist after creation")
	}
}

func TestCopyDirSkipsIgnored(t *testing.T) {
	m, templateDir := newTestManager(t)

	// Create files/dirs that should be skipped
	dirs := []string{"node_modules/pkg", "dist", ".git/objects"}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(templateDir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	// Create a file that should be kept
	os.WriteFile(filepath.Join(templateDir, "keep.txt"), []byte("yes"), 0644)
	// Create files in ignored dirs
	os.WriteFile(filepath.Join(templateDir, "node_modules/pkg/index.js"), []byte("skip"), 0644)
	os.WriteFile(filepath.Join(templateDir, ".git/config"), []byte("skip"), 0644)

	ws, err := m.CreateFrom("pipeline-6", templateDir)
	if err != nil {
		t.Fatalf("CreateFrom: %v", err)
	}

	files, err := ws.ListFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := f.Path
		if filepath.Base(filepath.Dir(p)) == "node_modules" || filepath.Dir(p) == ".git" || filepath.Dir(p) == "dist" {
			t.Errorf("ignored file should be skipped: %s", p)
		}
	}
}

func TestCreateFromInitializesGitRepo(t *testing.T) {
	m, templateDir := newTestManager(t)
	os.WriteFile(filepath.Join(templateDir, "file.txt"), []byte("data"), 0644)

	ws, err := m.CreateFrom("pipeline-7", templateDir)
	if err != nil {
		t.Fatal(err)
	}

	// Sandbox should have a .git directory
	gitDir := filepath.Join(ws.Root(), ".git")
	if _, err := os.Stat(gitDir); err != nil {
		t.Errorf("sandbox should have .git dir: %v", err)
	}
}

func TestWorkspaceInSandboxIsWorkspace(t *testing.T) {
	m, _ := newTestManager(t)
	ws, err := m.Create("pipeline-8")
	if err != nil {
		t.Fatal(err)
	}
	// Verify it's a proper workspace
	var _ *workspace.Workspace = ws
}
