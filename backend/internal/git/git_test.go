package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNewClientValidatesDir(t *testing.T) {
	_, err := NewClient("")
	if err == nil {
		t.Fatal("expected error for empty working directory")
	}
}

func TestNewClientFromWorkspace_Nil(t *testing.T) {
	_, err := NewClientFromWorkspace(nil)
	if err == nil {
		t.Fatal("expected error for nil workspace")
	}
}

func TestInitAndStatus(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Init
	if err := c.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	// IsGitRepo
	if !c.IsGitRepo(ctx) {
		t.Fatal("expected IsGitRepo to return true after init")
	}

	// Status should report clean
	status, err := c.Status(ctx)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !status.Clean {
		t.Fatal("expected clean repo after init")
	}
}

func TestAddAndCommit(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Init repo and set user config for commit.
	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")

	// Write a file.
	if err := c.WriteFile("hello.txt", "world"); err != nil {
		t.Fatal(err)
	}

	// Add
	if err := c.Add(ctx, "hello.txt"); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	// Status should show staged file.
	status, _ := c.Status(ctx)
	if status.Clean {
		t.Fatal("expected dirty status after add")
	}

	// Commit
	result, err := c.Commit(ctx, "initial commit")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if result.SHA == "" {
		t.Fatal("expected commit SHA")
	}
	if result.Message != "initial commit" {
		t.Fatalf("expected message 'initial commit', got %q", result.Message)
	}

	// Status should be clean after commit.
	status, _ = c.Status(ctx)
	if !status.Clean {
		t.Fatal("expected clean status after commit")
	}
}

func TestBranchOperations(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")
	c.WriteFile("file.txt", "content")
	c.Add(ctx)
	c.Commit(ctx, "initial")

	// Create branch without checkout.
	if err := c.CreateBranch(ctx, "feature-1", false); err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	// List branches.
	branches, err := c.ListBranches(ctx, false)
	if err != nil {
		t.Fatalf("ListBranches failed: %v", err)
	}
	if len(branches) < 2 {
		t.Fatalf("expected at least 2 branches, got %d", len(branches))
	}

	// Create and checkout new branch.
	if err := c.CreateBranch(ctx, "feature-2", true); err != nil {
		t.Fatalf("CreateBranch with checkout failed: %v", err)
	}

	currentBranch, _ := c.CurrentBranch(ctx)
	if currentBranch != "feature-2" {
		t.Fatalf("expected current branch 'feature-2', got %q", currentBranch)
	}

	// Delete branch (non-current).
	if err := c.DeleteBranch(ctx, "feature-1", false); err != nil {
		t.Fatalf("DeleteBranch failed: %v", err)
	}
}

func TestLog(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")

	// Create two commits.
	c.WriteFile("a.txt", "aaa")
	c.Add(ctx)
	c.Commit(ctx, "first commit")

	c.WriteFile("b.txt", "bbb")
	c.Add(ctx)
	c.Commit(ctx, "second commit")

	// Log
	entries, err := c.Log(ctx, 10, "", "", "")
	if err != nil {
		t.Fatalf("Log failed: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 log entries, got %d", len(entries))
	}
	// Most recent first.
	if entries[0].Message != "second commit" {
		t.Fatalf("expected first entry 'second commit', got %q", entries[0].Message)
	}
}

func TestTagOperations(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")
	c.WriteFile("f.txt", "data")
	c.Add(ctx)
	c.Commit(ctx, "initial")

	// Create lightweight tag.
	if err := c.CreateTag(ctx, "v1.0", "", ""); err != nil {
		t.Fatalf("CreateTag failed: %v", err)
	}

	// Create annotated tag.
	if err := c.CreateTag(ctx, "v2.0", "release v2.0", ""); err != nil {
		t.Fatalf("CreateTag annotated failed: %v", err)
	}

	// List tags.
	tags, err := c.ListTags(ctx)
	if err != nil {
		t.Fatalf("ListTags failed: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("expected 2 tags, got %d", len(tags))
	}

	// Delete tag.
	if err := c.DeleteTag(ctx, "v1.0"); err != nil {
		t.Fatalf("DeleteTag failed: %v", err)
	}

	tags, _ = c.ListTags(ctx)
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag after delete, got %d", len(tags))
	}
}

func TestRemoteOperations(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)

	// Add remote.
	if err := c.AddRemote(ctx, "origin", "https://github.com/test/repo.git"); err != nil {
		t.Fatalf("AddRemote failed: %v", err)
	}

	// Get remote URL.
	url, err := c.GetRemoteURL(ctx, "origin")
	if err != nil {
		t.Fatalf("GetRemoteURL failed: %v", err)
	}
	if url != "https://github.com/test/repo.git" {
		t.Fatalf("expected remote URL 'https://github.com/test/repo.git', got %q", url)
	}

	// List remotes.
	remotes, err := c.ListRemotes(ctx)
	if err != nil {
		t.Fatalf("ListRemotes failed: %v", err)
	}
	if len(remotes) == 0 {
		t.Fatal("expected at least one remote")
	}

	// Set remote URL.
	if err := c.SetRemoteURL(ctx, "origin", "https://github.com/test/repo2.git"); err != nil {
		t.Fatalf("SetRemoteURL failed: %v", err)
	}
	url, _ = c.GetRemoteURL(ctx, "origin")
	if url != "https://github.com/test/repo2.git" {
		t.Fatalf("expected updated URL, got %q", url)
	}

	// Remove remote.
	if err := c.RemoveRemote(ctx, "origin"); err != nil {
		t.Fatalf("RemoveRemote failed: %v", err)
	}
}

func TestStashOperations(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")
	c.WriteFile("f.txt", "original")
	c.Add(ctx)
	c.Commit(ctx, "initial")

	// Modify file.
	c.WriteFile("f.txt", "modified")

	// Stash push.
	if err := c.StashPush(ctx, "test stash", false); err != nil {
		t.Fatalf("StashPush failed: %v", err)
	}

	// Verify file is restored.
	content, _ := os.ReadFile(filepath.Join(dir, "f.txt"))
	if string(content) != "original" {
		t.Fatalf("expected file restored after stash, got %q", string(content))
	}

	// Stash list.
	entries, err := c.StashList(ctx)
	if err != nil {
		t.Fatalf("StashList failed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 stash entry, got %d", len(entries))
	}

	// Stash pop.
	if err := c.StashPop(ctx, 0); err != nil {
		t.Fatalf("StashPop failed: %v", err)
	}

	content, _ = os.ReadFile(filepath.Join(dir, "f.txt"))
	if string(content) != "modified" {
		t.Fatalf("expected file modified after pop, got %q", string(content))
	}
}

func TestValidateCommandRejectsUnsafe(t *testing.T) {
	tests := []struct {
		subcommand string
		args       []string
		wantErr    bool
	}{
		{"push", []string{"--force", "origin", "main"}, true},
		{"push", []string{"-f", "origin", "main"}, true},
		{"reset", []string{"--hard", "HEAD~1"}, true},
		{"log", []string{"--oneline"}, false},
		{"status", nil, false},
		{"filter-branch", nil, true},
		{"clean", []string{"-fd"}, true},
		{"push", []string{"origin", "main"}, false},
	}

	for _, tt := range tests {
		err := validateCommand(tt.subcommand, tt.args, false)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateCommand(%q, %v, false) = %v, wantErr %v", tt.subcommand, tt.args, err, tt.wantErr)
		}
	}
}

func TestValidateCommandForceAllowed(t *testing.T) {
	// Force push should be allowed when allowForce is true.
	err := validateCommand("push", []string{"--force", "origin", "main"}, true)
	if err != nil {
		t.Errorf("expected force push to be allowed with allowForce=true, got %v", err)
	}
}

func TestDryRunDoesNotMutate(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir, WithDryRun(true))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Init should be a no-op in dry-run.
	err = c.Init(ctx)
	if err != nil {
		t.Fatalf("Init in dry-run should not error: %v", err)
	}

	// Should NOT be a git repo.
	if c.IsGitRepo(ctx) {
		t.Fatal("dry-run should not have created a git repo")
	}

	// Verify no .git directory.
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Fatal("expected .git directory to not exist in dry-run mode")
	}
}

func TestDiff(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")

	// Initial commit.
	c.WriteFile("a.txt", "aaa")
	c.Add(ctx)
	c.Commit(ctx, "initial")

	// Modify and get diff.
	c.WriteFile("a.txt", "bbb")
	c.Add(ctx, "a.txt")

	diff, err := c.Diff(ctx, "", "", true)
	if err != nil {
		t.Fatalf("Diff failed: %v", err)
	}
	if diff.Raw == "" {
		t.Fatal("expected non-empty diff output")
	}
}

func TestCurrentBranchAndSHA(t *testing.T) {
	dir := t.TempDir()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Init(ctx)
	c.SetUserConfig(ctx, "Test User", "test@example.com")
	c.WriteFile("f.txt", "data")
	c.Add(ctx)
	c.Commit(ctx, "initial")

	branch, err := c.CurrentBranch(ctx)
	if err != nil {
		t.Fatalf("CurrentBranch failed: %v", err)
	}
	if branch == "" {
		t.Fatal("expected non-empty branch name")
	}

	sha, err := c.CurrentSHA(ctx)
	if err != nil {
		t.Fatalf("CurrentSHA failed: %v", err)
	}
	if len(sha) < 7 {
		t.Fatalf("expected SHA with at least 7 chars, got %q", sha)
	}
}

func TestParseRemoteURL(t *testing.T) {
	tests := []struct {
		url, owner, repo string
	}{
		{"git@github.com:octocat/hello.git", "octocat", "hello"},
		{"https://github.com/octocat/hello.git", "octocat", "hello"},
		{"https://github.com/octocat/hello", "octocat", "hello"},
		{"http://github.com/octocat/hello.git", "octocat", "hello"},
		{"not-a-url", "", ""},
	}

	for _, tt := range tests {
		owner, repo := ParseRemoteURL(tt.url)
		if owner != tt.owner || repo != tt.repo {
			t.Errorf("ParseRemoteURL(%q) = (%q, %q), want (%q, %q)",
				tt.url, owner, repo, tt.owner, tt.repo)
		}
	}
}

func TestExtractRemoteURL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"check out https://github.com/foo/bar.git for more", "https://github.com/foo/bar.git"},
		{"repo: git@github.com:foo/bar.git", "git@github.com:foo/bar.git"},
		{"no url here", ""},
	}

	for _, tt := range tests {
		got := ExtractRemoteURL(tt.input)
		if got != tt.want {
			t.Errorf("ExtractRemoteURL(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}
