package pipeline

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/workspace"
)

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	commands := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test User"},
		{"git", "add", "-A"},
		{"git", "commit", "--allow-empty", "-m", "initial"},
	}
	for _, cmdArgs := range commands {
		cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", strings.Join(cmdArgs, " "), err, out)
		}
	}
}

func TestDeployStagesDevelopSuccessFilesWithoutStashingTrackedChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "frontend", "src", "routes", "Article", "Article.jsx")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, dir)
	if err := os.WriteFile(path, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := workspace.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	stage := NewDeployStage(nil, ws, config.Default())
	out, err := stage.Process(context.Background(), &StageInput{
		Workspace:  ws,
		WorkingDir: dir,
		HumanInputs: map[string]string{
			"deploy": "local-only",
		},
		StageData: map[string]interface{}{
			"user_story":    "show reading time",
			"success_files": []string{"frontend/src/routes/Article/Article.jsx"},
			"test_status":   "passed",
			"lint_status":   "passed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ready, _ := out.Data["deploy_ready"].(bool); !ready {
		t.Fatalf("deploy_ready = false, data=%#v", out.Data)
	}
	if got := out.FilesModified; len(got) != 1 || got[0] != "frontend/src/routes/Article/Article.jsx" {
		t.Fatalf("FilesModified = %v, want staged Article.jsx", got)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "new\n" {
		t.Fatalf("deploy changed working tree content to %q, want new content preserved", content)
	}
	cmd := exec.Command("git", "stash", "list")
	cmd.Dir = dir
	stashes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(stashes)) != "" {
		t.Fatalf("deploy created a stash unexpectedly:\n%s", stashes)
	}
}

func TestDeployRefusesPlannedFilePathsWithoutDevelopSuccess(t *testing.T) {
	dir := t.TempDir()
	initGitRepo(t, dir)
	ws, err := workspace.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	stage := NewDeployStage(nil, ws, config.Default())
	out, err := stage.Process(context.Background(), &StageInput{
		Workspace:  ws,
		WorkingDir: dir,
		HumanInputs: map[string]string{
			"deploy": "local-only",
		},
		StageData: map[string]interface{}{
			"file_paths":  []string{"frontend/src/routes/Article/Article.jsx"},
			"test_status": "passed",
			"lint_status": "passed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if blocked, _ := out.Data["deploy_blocked"].(bool); !blocked {
		t.Fatalf("deploy_blocked = false, data=%#v", out.Data)
	}
	if len(out.FilesModified) != 0 {
		t.Fatalf("FilesModified = %v, want none", out.FilesModified)
	}
}
