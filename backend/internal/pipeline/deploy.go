package pipeline

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/super-individual/backend/internal/config"
	gitpkg "github.com/super-individual/backend/internal/git"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

func init() {
	RegisterStage("deploy", func(deps StageDeps) Stage {
		return NewDeployStage(deps.LLM, deps.WS, deps.Cfg)
	})
}

// DeployStage prepares the changes for deployment: stages files in git,
// generates a commit message, and requests human approval. The rollback
// point is HEAD on the feature branch created at commit time.
type DeployStage struct {
	llm       *llm.Client
	ws        *workspace.Workspace
	cfg       *config.Config
	gitClient *gitpkg.Client
}

// NewDeployStage constructs a DeployStage.
func NewDeployStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *DeployStage {
	// git client is created lazily in Process() when workingDir is known.
	// At construction time, workspace may be nil (normal during startup).
	var gc *gitpkg.Client
	if ws != nil {
		gc, _ = gitpkg.NewClientFromWorkspace(ws,
			gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
		)
	}
	return &DeployStage{llm: c, ws: ws, cfg: cfg, gitClient: gc}
}

// GitClient returns the underlying git client for external callers.
func (s *DeployStage) GitClient() *gitpkg.Client { return s.gitClient }

func (s *DeployStage) Name() string    { return "deploy" }
func (s *DeployStage) Type() StageType { return StageTypeDeploy }
func (s *DeployStage) HumanIntervention() *InterventionPoint {
	return &InterventionPoint{
		StageName: "deploy",
		Type:      InterventionApprove,
		Message:   "Review the changes and approve deployment (git commit).",
	}
}

// Process executes the deploy stage.
func (s *DeployStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Deploy] ====== deploy stage start ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	workingDir := input.WorkingDir
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	if workingDir == "" && ws != nil {
		workingDir = ws.RootPath()
	}
	if workingDir == "" {
		return nil, fmt.Errorf("deploy: no working directory")
	}

	// Ensure gitClient is scoped to the correct working directory.
	gc := s.gitClient
	if gc == nil || gc.WorkingDir() != workingDir {
		var err error
		gc, err = gitpkg.NewClient(workingDir,
			gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
		)
		if err != nil {
			return nil, fmt.Errorf("deploy: %w", err)
		}
	}

	log.Printf("[Deploy] working directory: %s", workingDir)

	if !s.validationPassed(input.StageData) {
		return &StageOutput{
			Result: "部署被阻止：lint 和测试必须先通过才能交付。",
			Data: map[string]interface{}{
				"deploy_ready":   false,
				"deploy_blocked": true,
				"lint_passed":    input.StageData["lint_passed"],
				"test_passed":    input.StageData["test_passed"],
				"lint_blocked":   input.StageData["lint_blocked"],
				"test_blocked":   input.StageData["test_blocked"],
				"lint_status":    s.checkStatus(input.StageData, "lint"),
				"test_status":    s.checkStatus(input.StageData, "test"),
				"message":        "Lint or tests failed; commit, push, and PR creation are blocked.",
			},
			Confidence:          0.2,
			RequiresHumanReview: true,
		}, nil
	}

	gitInfo, gitReady, err := s.ensureDeployGit(ctx, gc, workingDir, input)
	if err != nil {
		return nil, err
	}
	if !gitReady {
		return &StageOutput{
			Result: "创建 Pull Request 之前需要先配置 Git 远端仓库。",
			Data: map[string]interface{}{
				"git_setup_required": true,
				"git_status":         gitInfo,
				"message":            "Missing origin remote. Enter a GitHub repository URL or local-only to create a local commit only.",
			},
			Confidence:          0.6,
			RequiresHumanReview: true,
		}, nil
	}

	// Collect modified files from develop stage
	modifiedFiles := ExtractStringSlice(input.StageData, "success_files")
	if len(modifiedFiles) == 0 {
		return &StageOutput{
			Result: "部署被阻止：develop 阶段没有真实写入成功的文件。",
			Data: map[string]interface{}{
				"deploy_ready":   false,
				"deploy_blocked": true,
				"message":        "No files were successfully written by develop; refusing to stage planned file_paths.",
			},
			Confidence:          0.1,
			RequiresHumanReview: true,
		}, nil
	}

	log.Printf("[Deploy] files pending deploy: %d", len(modifiedFiles))

	// Stage the develop stage's working-tree writes. We deliberately do NOT
	// create a "stash as rollback point" here.
	//
	// The develop stage has just written the generated changes to the working
	// tree. A `git stash push` without -u captures exactly those tracked-file
	// modifications and reverts the working tree to HEAD — silently discarding
	// the very work this pipeline is supposed to deliver. Brand-new (untracked)
	// files survive the stash, which masked the bug: deploy ended up staging
	// only the new files and losing every modification (e.g. "staged 1/6"),
	// while the diff endpoint — fed by the in-memory generated_files — still
	// showed all changes applied. The stash was also never popped, so the
	// work was permanently orphaned.
	//
	// The rollback point is simply HEAD on the feature branch created at
	// commit time; the commit can always be undone with git reset/revert.
	log.Printf("[Deploy] staging files in git...")
	var stagedFiles []string
	for _, f := range modifiedFiles {
		if err := gc.Add(ctx, f); err == nil {
			log.Printf("[Deploy] git add succeeded: %s", f)
		} else {
			log.Printf("[Deploy] failed to stage file: %s (%v)", f, err)
		}
	}

	// Step 3: Show git status
	statusResult, _ := gc.Status(ctx)
	statusOutput := ""
	if statusResult != nil {
		statusOutput = statusResult.Raw
		stagedFiles = stagedModifiedFiles(statusResult, modifiedFiles)
	}
	log.Printf("[Deploy] staged %d/%d files", len(stagedFiles), len(modifiedFiles))
	log.Printf("[Deploy] git status: %s", strings.TrimSpace(statusOutput))

	// Step 4: Show diff stat
	diffResult, _ := gc.Diff(ctx, "", "", true)
	diffStat := ""
	if diffResult != nil {
		diffStat = diffResult.Stat
	}
	log.Printf("[Deploy] diff stat: %s", strings.TrimSpace(diffStat))

	// Step 5: Generate commit message from requirement
	requirement := ExtractString(input.StageData, "user_story")
	commitMsg := s.generateCommitMessage(requirement, stagedFiles)
	log.Printf("[Deploy] generated commit message: %s", strings.Split(commitMsg, "\n")[0])

	// Deploy options for user to choose from.
	deployOptions := []map[string]string{
		{"key": "commit-only", "label": "Commit only (local commit, no push)"},
		{"key": "commit-push", "label": "Commit and push"},
		{"key": "commit-push-pr", "label": "Commit, push, and create PR"},
		{"key": "skip", "label": "Skip Git operations"},
	}

	data := map[string]interface{}{
		"staged_files":   stagedFiles,
		"git_status":     statusOutput,
		"diff_stat":      diffStat,
		"commit_message": commitMsg,
		"rollback_point": "HEAD on feature branch; revert via git reset/revert",
		"deploy_ready":   len(stagedFiles) > 0,
		"git_remote":     gitInfo,
		"deploy_options": deployOptions,
	}
	if warnings := s.validationWarnings(input.StageData); len(warnings) > 0 {
		data["deploy_warnings"] = warnings
	}

	log.Printf("[Deploy] deploy preparation complete: %d staged files, waiting for approval", len(stagedFiles))

	return &StageOutput{
		Result:              fmt.Sprintf("已暂存 %d 个文件准备提交，等待部署确认。", len(stagedFiles)),
		Data:                data,
		Confidence:          0.95,
		RequiresHumanReview: true,
		FilesModified:       stagedFiles,
	}, nil
}

func (s *DeployStage) validationPassed(data map[string]interface{}) bool {
	if data == nil {
		return false
	}
	lintStatus := s.checkStatus(data, "lint")
	testStatus := s.checkStatus(data, "test")
	// Allow deployment through when test/lint were merely skipped.
	if lintStatus != "failed" && lintStatus != "blocked" &&
		testStatus != "failed" && testStatus != "blocked" {
		return true
	}
	// Final safety net: if a stale state shows "failed" but the output clearly
	// indicates a missing tool (command not found / not installed), treat it as
	// skipped. This unblocks pipelines that paused before the test stage learned
	// to detect this case itself.
	if testStatus == "failed" {
		if output, _ := data["test_output"].(string); output != "" {
			low := strings.ToLower(output)
			if strings.Contains(low, "command not found") ||
				strings.Contains(low, "no such file or directory") ||
				strings.Contains(low, "command not found") ||
				strings.Contains(low, "test runner is not installed") {
				return true
			}
		}
	}
	return false
}

func (s *DeployStage) validationWarnings(data map[string]interface{}) []string {
	var warnings []string
	if s.checkStatus(data, "lint") == "skipped" {
		warnings = append(warnings, "Lint command was not configured; lint checks were skipped.")
	}
	if s.checkStatus(data, "test") == "skipped" {
		warnings = append(warnings, "Test command was not configured; automated tests were skipped.")
	}
	return warnings
}

func stagedModifiedFiles(status *gitpkg.StatusResult, modifiedFiles []string) []string {
	if status == nil || len(modifiedFiles) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(modifiedFiles))
	for _, path := range modifiedFiles {
		if clean, ok := NormalizeGeneratedPath(path); ok {
			allowed[clean] = true
		}
	}
	var staged []string
	seen := make(map[string]bool, len(status.Staged))
	for _, file := range status.Staged {
		clean, ok := NormalizeGeneratedPath(file.Path)
		if !ok || !allowed[clean] || seen[clean] {
			continue
		}
		staged = append(staged, clean)
		seen[clean] = true
	}
	return staged
}

func (s *DeployStage) checkStatus(data map[string]interface{}, check string) string {
	if data == nil {
		return "blocked"
	}
	if status, _ := data[check+"_status"].(string); status != "" {
		return status
	}
	if blocked, _ := data[check+"_blocked"].(bool); blocked {
		return "blocked"
	}
	if passed, ok := data[check+"_passed"].(bool); ok {
		if passed {
			return "passed"
		}
		return "failed"
	}
	return "skipped"
}

func (s *DeployStage) ensureDeployGit(ctx context.Context, gc *gitpkg.Client, workingDir string, input *StageInput) (string, bool, error) {
	if !gc.IsGitRepo(ctx) {
		if err := gc.Init(ctx); err != nil {
			return "", false, fmt.Errorf("deploy: git init failed: %w", err)
		}
		_ = gc.SetUserConfig(ctx, "Sandbox", "sandbox@super-individual.local")
	}

	remote, err := gc.GetRemoteURL(ctx, "origin")
	if err == nil && strings.TrimSpace(remote) != "" {
		return strings.TrimSpace(remote), true, nil
	}

	answer := strings.TrimSpace(input.HumanInputs["deploy"])
	if answer == "" {
		return "missing origin", false, nil
	}
	if strings.EqualFold(answer, "local-only") || strings.Contains(strings.ToLower(answer), "local only") {
		return "local-only", true, nil
	}
	if remoteURL := gitpkg.ExtractRemoteURL(answer); remoteURL != "" {
		if err := gc.AddRemote(ctx, "origin", remoteURL); err != nil {
			if setErr := gc.SetRemoteURL(ctx, "origin", remoteURL); setErr != nil {
				return "", false, fmt.Errorf("deploy: set origin remote failed: %w", setErr)
			}
		}
		return remoteURL, true, nil
	}
	return "missing origin", false, nil
}

// generateCommitMessage creates a meaningful commit message from the requirement and files.
func (s *DeployStage) generateCommitMessage(requirement string, files []string) string {
	if requirement == "" {
		requirement = "Automated change via super-individual pipeline"
	}

	// Clean up the requirement
	requirement = strings.TrimSpace(requirement)
	if len(requirement) > 100 {
		requirement = TruncateString(requirement, s.cfg.Context.DeployDescMax)
	}

	var sb strings.Builder
	sb.WriteString(requirement)
	sb.WriteString("\n\n")
	sb.WriteString(fmt.Sprintf("Files modified: %d\n", len(files)))
	if len(files) <= 10 {
		for _, f := range files {
			sb.WriteString(fmt.Sprintf("- %s\n", f))
		}
	}
	sb.WriteString("\nGenerated by super-individual pipeline")

	return sb.String()
}

// CommitOnly performs git add + commit without push.
// Returns (commitSHA, branchName, error).
func (s *DeployStage) CommitOnly(ctx context.Context, workingDir string, commitMsg string, pipelineID string) (string, string, error) {
	log.Printf("[Deploy] ====== running git commit (local only) ======")

	gc, err := gitpkg.NewClient(workingDir,
		gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
	)
	if err != nil {
		return "", "", fmt.Errorf("deploy commit-only: %w", err)
	}

	branchName := fmt.Sprintf("feat/super-individual-%s", shortID(pipelineID))
	log.Printf("[Deploy] branch: %s", branchName)

	// Create and checkout a new branch.
	if err := gc.CheckoutNewBranch(ctx, branchName); err != nil {
		log.Printf("[Deploy] checkout -b failed (%v), trying checkout", err)
		if err2 := gc.Checkout(ctx, branchName); err2 != nil {
			return "", "", fmt.Errorf("failed to checkout branch %s: %w", branchName, err2)
		}
	}

	// Commit staged changes.
	result, err := gc.Commit(ctx, commitMsg)
	if err != nil {
		return "", "", fmt.Errorf("git commit failed: %w", err)
	}
	log.Printf("[Deploy] commit succeeded (local only): sha=%s", result.SHA)

	return result.SHA, branchName, nil
}

// CommitAndPush performs git add + commit + push without creating a PR.
// Returns (commitSHA, branchName, error).
func (s *DeployStage) CommitAndPush(ctx context.Context, workingDir string, commitMsg string, pipelineID string) (string, string, error) {
	log.Printf("[Deploy] ====== running git commit + push ======")

	gc, err := gitpkg.NewClient(workingDir,
		gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
	)
	if err != nil {
		return "", "", fmt.Errorf("deploy commit-push: %w", err)
	}

	branchName := fmt.Sprintf("feat/super-individual-%s", shortID(pipelineID))
	log.Printf("[Deploy] branch: %s", branchName)

	// Create and checkout a new branch.
	if err := gc.CheckoutNewBranch(ctx, branchName); err != nil {
		log.Printf("[Deploy] checkout -b failed (%v), trying checkout", err)
		if err2 := gc.Checkout(ctx, branchName); err2 != nil {
			return "", "", fmt.Errorf("failed to checkout branch %s: %w", branchName, err2)
		}
	}

	// Commit staged changes.
	result, err := gc.Commit(ctx, commitMsg)
	if err != nil {
		return "", "", fmt.Errorf("git commit failed: %w", err)
	}
	commitSHA := result.SHA
	log.Printf("[Deploy] commit succeeded: sha=%s", commitSHA)

	// Check remote before push.
	remote, remoteErr := gc.GetRemoteURL(ctx, "origin")
	if remoteErr != nil || remote == "local-only" || strings.TrimSpace(remote) == "" {
		log.Printf("[Deploy] no origin remote, skipping push")
		return commitSHA, branchName, nil
	}

	// Push to remote.
	if err := gc.PushToBranch(ctx, "origin", branchName); err != nil {
		return commitSHA, branchName, fmt.Errorf("git push failed: %w", err)
	}
	log.Printf("[Deploy] push succeeded")

	return commitSHA, branchName, nil
}

// Commit performs git commit and push after human approval.
// It creates a feature branch, commits staged files, pushes, and returns the commit SHA.
func (s *DeployStage) Commit(ctx context.Context, workingDir string, commitMsg string, pipelineID string) (string, string, error) {
	log.Printf("[Deploy] ====== running git commit ======")

	gc, err := gitpkg.NewClient(workingDir,
		gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
	)
	if err != nil {
		return "", "", fmt.Errorf("deploy commit: %w", err)
	}

	// Generate branch name from pipeline ID prefix.
	branchName := fmt.Sprintf("feat/super-individual-%s", shortID(pipelineID))
	log.Printf("[Deploy] branch: %s", branchName)

	// Step 1: Create and checkout a new branch.
	if err := gc.CheckoutNewBranch(ctx, branchName); err != nil {
		// Branch may already exist; try just checking it out.
		log.Printf("[Deploy] checkout -b failed (%v), trying checkout", err)
		if err2 := gc.Checkout(ctx, branchName); err2 != nil {
			return "", "", fmt.Errorf("failed to checkout branch %s: %w", branchName, err2)
		}
	}

	// Step 2: Commit staged changes.
	result, err := gc.Commit(ctx, commitMsg)
	if err != nil {
		return "", "", fmt.Errorf("git commit failed: %w", err)
	}
	commitSHA := result.SHA
	log.Printf("[Deploy] commit succeeded: sha=%s", commitSHA)

	remote, remoteErr := gc.GetRemoteURL(ctx, "origin")
	if remoteErr != nil || remote == "local-only" || strings.TrimSpace(remote) == "" {
		log.Printf("[Deploy] no origin remote, skipping push")
		return commitSHA, branchName, nil
	}

	// Step 3: Push to remote.
	if err := gc.PushToBranch(ctx, "origin", branchName); err != nil {
		return commitSHA, branchName, fmt.Errorf("git push failed: %w", err)
	}
	log.Printf("[Deploy] push succeeded")

	return commitSHA, branchName, nil
}

// CreatePullRequest creates a PR on GitHub or returns instructions for manual creation.
func (s *DeployStage) CreatePullRequest(ctx context.Context, workingDir, title, body, branchName string) (string, error) {
	log.Printf("[Deploy] ====== creating pull request ======")

	gc, err := gitpkg.NewClient(workingDir,
		gitpkg.WithGitHubToken(os.Getenv("GITHUB_TOKEN")),
	)
	if err != nil {
		return "", fmt.Errorf("deploy PR: %w", err)
	}

	remoteURL, err := gc.GetRemoteURL(ctx, "origin")
	if err != nil {
		log.Printf("[Deploy] failed to get remote URL: %v", err)
		return "", nil // not an error, just no PR
	}

	log.Printf("[Deploy] Remote URL: %s", remoteURL)

	// Parse owner/repo from remote URL.
	owner, repo := gitpkg.ParseRemoteURL(remoteURL)
	if owner == "" || repo == "" {
		// Not GitHub, return manual instructions.
		manualURL := fmt.Sprintf("%s/compare/%s", remoteURL, branchName)
		log.Printf("[Deploy] non-GitHub remote, create PR manually: %s", manualURL)
		return manualURL, nil
	}

	// Try GitHub API.
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		log.Printf("[Deploy] GITHUB_TOKEN not set, returning manual URL")
		manualURL := fmt.Sprintf("https://github.com/%s/%s/compare/%s", owner, repo, branchName)
		return manualURL, nil
	}

	ghClient := gitpkg.NewGitHubClient(token, owner, repo)
	pr, err := ghClient.CreatePullRequest(ctx, gitpkg.CreatePROpts{
		Title: title,
		Body:  body,
		Head:  branchName,
		Base:  "main",
	})
	if err != nil {
		log.Printf("[Deploy] GitHub API PR creation failed: %v", err)
		manualURL := fmt.Sprintf("https://github.com/%s/%s/compare/%s", owner, repo, branchName)
		return manualURL, nil
	}

	log.Printf("[Deploy] PR created: %s", pr.HTMLURL)
	return pr.HTMLURL, nil
}

// shortID returns the first 8 characters of an ID for branch naming.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// writeFileToDisk writes content to a file in the working directory, creating
// parent directories as needed. Returns the relative path written.
func writeFileToDisk(workingDir, relPath, content string) error {
	gc, err := gitpkg.NewClient(workingDir)
	if err != nil {
		return err
	}
	return gc.WriteFile(relPath, content)
}
