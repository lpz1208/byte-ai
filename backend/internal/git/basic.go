package git

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// IsGitRepo returns true if the working directory is inside a git repo.
// In dry-run mode, checks the filesystem directly.
func (c *Client) IsGitRepo(ctx context.Context) bool {
	if c.dryRun {
		_, err := os.Stat(filepath.Join(c.workingDir, ".git"))
		return err == nil
	}
	_, _, err := c.run(ctx, "rev-parse", "--git-dir")
	return err == nil
}

// Init initializes a new git repository.
func (c *Client) Init(ctx context.Context) error {
	_, _, err := c.run(ctx, "init", c.workingDir)
	return err
}

// Clone clones a repository into a destination directory.
// If destDir is empty, derives the directory name from the URL.
// If branch is non-empty, clones only that branch (--single-branch).
func (c *Client) Clone(ctx context.Context, url, branch, destDir string) (*CloneResult, error) {
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "-b", branch, "--single-branch")
	}
	args = append(args, url)
	if destDir != "" {
		args = append(args, destDir)
	}

	_, _, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}

	// Determine actual target directory.
	dir := destDir
	if dir == "" {
		// Derive from URL: strip .git, take last path segment.
		base := url
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		if idx := strings.LastIndex(base, ":"); idx >= 0 {
			base = base[idx+1:]
		}
		dir = strings.TrimSuffix(base, ".git")
	}

	// Get current branch name.
	branchName := branch
	if branchName == "" {
		// Try HEAD.
		subClient, subErr := NewClient(filepath.Join(c.workingDir, dir))
		if subErr == nil {
			if name, err := subClient.CurrentBranch(ctx); err == nil {
				branchName = name
			}
		}
	}

	return &CloneResult{
		Dir:    dir,
		Branch: branchName,
		Remote: url,
	}, nil
}

// Status returns the working tree status.
func (c *Client) Status(ctx context.Context) (*StatusResult, error) {
	// Use porcelain format for reliable parsing.
	raw, err := c.runCombined(ctx, "status", "--porcelain=v2", "--branch")
	if err != nil {
		return nil, err
	}

	result := &StatusResult{Raw: raw}
	lines := strings.Split(strings.TrimSpace(raw), "\n")

	var staged, unstaged []FileStatus
	var untracked []string

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}

		// Branch header: # branch.head main
		if strings.HasPrefix(line, "# branch.head ") {
			result.Branch = strings.TrimPrefix(line, "# branch.head ")
			continue
		}
		// Clean indicator: # branch.oid <sha>
		// We detect clean by absence of file entries below.

		// Porcelain v2 format:
		// 1 <xy> <sub> <mH> <mI> <mW> <hH> <hI> <path>
		if len(line) > 2 && line[0] == '1' {
			fields := strings.Split(line, " ")
			if len(fields) < 9 {
				continue
			}
			xy := fields[1]
			path := fields[8]
			// Check for renamed files (extra field for orig path).
			if len(fields) > 9 {
				path = strings.Join(fields[8:], " ")
			}

			// Staged: index (left of xy)
			if xy[0] != '.' && xy[0] != '?' {
				staged = append(staged, FileStatus{
					Path:   path,
					Status: string(xy[0]),
				})
			}
			// Unstaged: worktree (right of xy)
			if len(xy) > 1 && xy[1] != '.' && xy[1] != '?' {
				unstaged = append(unstaged, FileStatus{
					Path:   path,
					Status: string(xy[1]),
				})
			}
			continue
		}

		// Untracked: ? <path>
		if len(line) > 2 && line[0] == '?' {
			path := strings.TrimSpace(line[2:])
			if path != "" {
				untracked = append(untracked, path)
			}
		}
	}

	result.Staged = staged
	result.Unstaged = unstaged
	result.Untracked = untracked
	result.Clean = len(staged) == 0 && len(unstaged) == 0 && len(untracked) == 0

	// If branch is still empty, try a simpler approach.
	if result.Branch == "" {
		result.Branch, _ = c.CurrentBranch(ctx)
	}

	return result, nil
}

// Add stages files for the next commit.
// If paths is empty, stages all changes (git add -A).
func (c *Client) Add(ctx context.Context, paths ...string) error {
	args := []string{"add"}
	if len(paths) == 0 {
		args = append(args, "-A")
	} else {
		args = append(args, paths...)
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// Commit creates a commit with the given message.
func (c *Client) Commit(ctx context.Context, message string) (*CommitResult, error) {
	_, _, err := c.run(ctx, "commit", "-m", message)
	if err != nil {
		return nil, err
	}

	sha, _ := c.CurrentSHA(ctx)
	branch, _ := c.CurrentBranch(ctx)

	return &CommitResult{
		SHA:     sha,
		Branch:  branch,
		Message: message,
	}, nil
}

// Push pushes local commits to a remote.
// If remote is empty, defaults to "origin". If refspec is empty, pushes current branch.
func (c *Client) Push(ctx context.Context, remote, refspec string) error {
	if remote == "" {
		remote = "origin"
	}
	args := []string{"push", "-u", remote}
	if refspec != "" {
		args = append(args, refspec)
	} else {
		args = append(args, "HEAD")
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// PushToBranch pushes the current branch to a named remote branch.
func (c *Client) PushToBranch(ctx context.Context, remote, branchName string) error {
	if remote == "" {
		remote = "origin"
	}
	_, _, err := c.run(ctx, "push", "-u", remote, "HEAD:"+branchName)
	return err
}

// Pull fetches and merges from a remote.
func (c *Client) Pull(ctx context.Context, remote, branch string) error {
	if remote == "" {
		remote = "origin"
	}
	args := []string{"pull", remote}
	if branch != "" {
		args = append(args, branch)
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// ListBranches returns all branches.
func (c *Client) ListBranches(ctx context.Context, all bool) ([]BranchInfo, error) {
	args := []string{"branch", "--verbose"}
	if all {
		args = []string{"branch", "-a", "--verbose"}
	}

	out, err := c.runCombined(ctx, args...)
	if err != nil {
		return nil, err
	}

	var branches []BranchInfo
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		current := false
		if strings.HasPrefix(line, "* ") {
			current = true
			line = line[2:]
		} else if strings.HasPrefix(line, "+ ") {
			// worktree marker
			line = line[2:]
		} else if strings.HasPrefix(line, "  ") {
			line = line[2:]
		}

		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		upstream := ""
		// Parse upstream from bracket: [origin/main]
		for _, f := range fields {
			if strings.HasPrefix(f, "[") && strings.HasSuffix(f, "]") {
				upstream = strings.Trim(f, "[]")
				// Strip tracking info like ": ahead 1"
				if idx := strings.Index(upstream, ":"); idx >= 0 {
					upstream = upstream[:idx]
				}
			}
		}

		remote := ""
		if strings.HasPrefix(name, "remotes/") {
			remote = name
		}

		branches = append(branches, BranchInfo{
			Name:     name,
			Current:  current,
			Remote:   remote,
			Upstream: upstream,
		})
	}
	return branches, nil
}

// CreateBranch creates a new branch.
// If checkout is true, also switches to the new branch.
func (c *Client) CreateBranch(ctx context.Context, name string, checkout bool) error {
	if checkout {
		_, _, err := c.run(ctx, "checkout", "-b", name)
		return err
	}
	_, _, err := c.run(ctx, "branch", name)
	return err
}

// DeleteBranch deletes a branch.
func (c *Client) DeleteBranch(ctx context.Context, name string, force bool) error {
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, _, err := c.run(ctx, "branch", flag, name)
	return err
}

// Checkout switches branches or restores files.
func (c *Client) Checkout(ctx context.Context, ref string) error {
	_, _, err := c.run(ctx, "checkout", ref)
	return err
}

// CheckoutNewBranch creates and switches to a new branch.
func (c *Client) CheckoutNewBranch(ctx context.Context, name string) error {
	_, _, err := c.run(ctx, "checkout", "-b", name)
	return err
}

// Log returns commit history.
// count=0 means all commits; since/until filter by date; ref specifies starting point.
func (c *Client) Log(ctx context.Context, count int, since, until, ref string) ([]LogEntry, error) {
	args := []string{"log", "--format=%H%x00%an%x00%aI%x00%s%x00%P"}
	if count > 0 {
		args = append(args, "-n", strconv.Itoa(count))
	}
	if since != "" {
		args = append(args, "--since="+since)
	}
	if until != "" {
		args = append(args, "--until="+until)
	}
	if ref != "" {
		args = append(args, ref)
	}

	out, err := c.runCombined(ctx, args...)
	if err != nil {
		return nil, err
	}

	var entries []LogEntry
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x00", 5)
		if len(parts) < 4 {
			continue
		}
		date, _ := time.Parse(time.RFC3339, strings.TrimSpace(parts[2]))
		var parents []string
		if len(parts) >= 5 && parts[4] != "" {
			parents = strings.Fields(parts[4])
		}
		entries = append(entries, LogEntry{
			SHA:     strings.TrimSpace(parts[0]),
			Author:  strings.TrimSpace(parts[1]),
			Date:    date,
			Message: strings.TrimSpace(parts[3]),
			Parents: parents,
		})
	}
	return entries, nil
}

// Diff returns diff output.
// If ref1 is empty, shows unstaged changes. If ref1 is set but ref2 is empty, shows
// changes in ref1. If both are set, shows diff between them.
// If cached is true, shows staged changes.
func (c *Client) Diff(ctx context.Context, ref1, ref2 string, cached bool, paths ...string) (*DiffResult, error) {
	args := []string{"diff"}
	if cached {
		args = append(args, "--cached")
	}
	if ref1 != "" && ref2 != "" {
		args = append(args, ref1+".."+ref2)
	} else if ref1 != "" {
		args = append(args, ref1)
	}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}

	out, err := c.runCombined(ctx, args...)
	if err != nil {
		return nil, err
	}

	// Get stat output separately for summary.
	statArgs := []string{"diff", "--stat"}
	if cached {
		statArgs = append(statArgs, "--cached")
	}
	if ref1 != "" && ref2 != "" {
		statArgs = append(statArgs, ref1+".."+ref2)
	} else if ref1 != "" {
		statArgs = append(statArgs, ref1)
	}
	if len(paths) > 0 {
		statArgs = append(statArgs, "--")
		statArgs = append(statArgs, paths...)
	}
	stat, _ := c.runCombined(ctx, statArgs...)

	return &DiffResult{
		Raw:  out,
		Stat: stat,
		// Files are parsed from raw diff if needed.
	}, nil
}

// Show returns details of a commit or object.
func (c *Client) Show(ctx context.Context, ref string) (string, error) {
	return c.runCombined(ctx, "show", ref)
}

// ShowBlob returns the content of a path as it exists in the given ref
// (e.g. "HEAD"), i.e. the committed baseline — not the working-tree state.
// It is used to recover a file's pre-change original even after develop has
// written the modified content to the working tree. An error is returned when
// the path is not tracked in the ref (a brand-new file); callers typically
// treat that as "no baseline".
func (c *Client) ShowBlob(ctx context.Context, ref, path string) (string, error) {
	out, _, err := c.run(ctx, "show", ref+":"+path)
	return out, err
}

// CurrentBranch returns the name of the current branch.
func (c *Client) CurrentBranch(ctx context.Context) (string, error) {
	out, err := c.runCombined(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// CurrentSHA returns the SHA of the current HEAD commit.
func (c *Client) CurrentSHA(ctx context.Context) (string, error) {
	out, err := c.runCombined(ctx, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// RevParse runs git rev-parse and returns the result.
func (c *Client) RevParse(ctx context.Context, ref string) (string, error) {
	out, err := c.runCombined(ctx, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Config sets or gets a git config value.
func (c *Client) Config(ctx context.Context, key, value string) error {
	if value != "" {
		_, _, err := c.run(ctx, "config", key, value)
		return err
	}
	_, err := c.runCombined(ctx, "config", "--get", key)
	return err
}

// SetUserConfig sets user.name and user.email for the local repo.
func (c *Client) SetUserConfig(ctx context.Context, name, email string) error {
	if name != "" {
		if _, _, err := c.run(ctx, "config", "user.name", name); err != nil {
			return err
		}
	}
	if email != "" {
		if _, _, err := c.run(ctx, "config", "user.email", email); err != nil {
			return err
		}
	}
	return nil
}

// WriteFile writes a file to the working directory, creating parent dirs as needed.
func (c *Client) WriteFile(relPath, content string) error {
	absPath := filepath.Join(c.workingDir, filepath.Clean(relPath))
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(absPath, []byte(content), 0o644)
}
