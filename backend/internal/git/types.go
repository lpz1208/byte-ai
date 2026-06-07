package git

import (
	"time"
)

// Option configures a Client.
type Option func(*Client)

// WithDryRun enables dry-run mode: commands are logged but not executed.
func WithDryRun(dryRun bool) Option {
	return func(c *Client) { c.dryRun = dryRun }
}

// WithGitHubToken sets the GitHub API token for PR/Issue operations.
func WithGitHubToken(token string) Option {
	return func(c *Client) { c.githubToken = token }
}

// WithTimeout sets the default command timeout for git operations.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.timeout = d }
}

// ForceOption permits destructive operations (force push, reset --hard, etc.).
func ForceOption() Option {
	return func(c *Client) { c.allowForce = true }
}

// ---------------------------------------------------------------------------
// Result types — all JSON-serializable for stage data passing.
// ---------------------------------------------------------------------------

// StatusResult holds parsed output of git status.
type StatusResult struct {
	Branch    string       `json:"branch"`
	Clean     bool         `json:"clean"`
	Staged    []FileStatus `json:"staged,omitempty"`
	Unstaged  []FileStatus `json:"unstaged,omitempty"`
	Untracked []string     `json:"untracked,omitempty"`
	Raw       string       `json:"raw"`
}

// FileStatus describes a single file's git state.
type FileStatus struct {
	Path   string `json:"path"`
	Status string `json:"status"` // e.g. "M", "A", "D", "R", "??""
}

// CommitResult holds the result of a commit.
type CommitResult struct {
	SHA     string `json:"sha"`
	Branch  string `json:"branch"`
	Message string `json:"message"`
	Output  string `json:"output"`
}

// CloneResult holds the result of a clone.
type CloneResult struct {
	Dir    string `json:"dir"`
	Branch string `json:"branch"`
	Remote string `json:"remote"`
}

// LogEntry represents a single commit from git log.
type LogEntry struct {
	SHA     string    `json:"sha"`
	Author  string    `json:"author"`
	Date    time.Time `json:"date"`
	Message string    `json:"message"`
	Parents []string  `json:"parents,omitempty"`
}

// DiffResult holds unified diff output.
type DiffResult struct {
	Files []DiffFile `json:"files,omitempty"`
	Raw   string     `json:"raw"`
	Stat  string     `json:"stat"`
}

// DiffFile is a per-file diff summary.
type DiffFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

// BranchInfo describes a branch.
type BranchInfo struct {
	Name     string `json:"name"`
	Current  bool   `json:"current"`
	Remote   string `json:"remote,omitempty"`
	Upstream string `json:"upstream,omitempty"`
}

// RemoteInfo describes a remote.
type RemoteInfo struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Type string `json:"type"` // "fetch" or "push"
}

// TagInfo describes a tag.
type TagInfo struct {
	Name   string `json:"name"`
	Target string `json:"target"` // commit SHA
}

// StashEntry describes a stash.
type StashEntry struct {
	Index   int    `json:"index"`
	Message string `json:"message"`
	Branch  string `json:"branch"`
}

// MergeResult holds the outcome of a merge.
type MergeResult struct {
	Success     bool     `json:"success"`
	FastForward bool     `json:"fast_forward"`
	Conflicts   []string `json:"conflicts,omitempty"`
	SHA         string   `json:"sha,omitempty"`
	Output      string   `json:"output"`
}

// RebaseResult holds the outcome of a rebase.
type RebaseResult struct {
	Success   bool     `json:"success"`
	Conflicts []string `json:"conflicts,omitempty"`
	Output    string   `json:"output"`
}

// ---------------------------------------------------------------------------
// GitHub API types
// ---------------------------------------------------------------------------

// GitHubPR represents a pull request.
type GitHubPR struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
	Head    string `json:"head"`
	Base    string `json:"base"`
}

// GitHubIssue represents an issue.
type GitHubIssue struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
}

// GitHubComment represents a PR or issue comment.
type GitHubComment struct {
	ID      int    `json:"id"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
}

// CreatePROpts holds the parameters for creating a pull request.
type CreatePROpts struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Draft bool   `json:"draft"`
}
