package git

import "fmt"

// Error represents a git command failure with structured context.
type Error struct {
	Subcommand string   `json:"subcommand"`
	Args       []string `json:"args"`
	WorkingDir string   `json:"working_dir"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	ExitCode   int      `json:"exit_code"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("git %s failed (exit %d) in %s: %s",
		e.Subcommand, e.ExitCode, e.WorkingDir, e.Stderr)
}

// UnsafeCommandError is returned when a command fails safety validation.
type UnsafeCommandError struct {
	Subcommand string `json:"subcommand"`
	Flag       string `json:"flag,omitempty"`
	Message    string `json:"message"`
}

func (e *UnsafeCommandError) Error() string {
	return e.Message
}

// MergeConflictError is returned when a merge or rebase has conflicts.
type MergeConflictError struct {
	Conflicts []string `json:"conflicts"`
	Output    string   `json:"output"`
}

func (e *MergeConflictError) Error() string {
	return fmt.Sprintf("merge conflict in %d files: %v", len(e.Conflicts), e.Conflicts)
}

// NotGitRepoError is returned when the working directory is not a git repo.
type NotGitRepoError struct {
	Path string `json:"path"`
}

func (e *NotGitRepoError) Error() string {
	return fmt.Sprintf("not a git repository: %s", e.Path)
}

// GitHubAPIError wraps a GitHub REST API error response.
type GitHubAPIError struct {
	StatusCode int    `json:"status_code"`
	Message    string `json:"message"`
	URL        string `json:"url"`
}

func (e *GitHubAPIError) Error() string {
	return fmt.Sprintf("GitHub API %d: %s (%s)", e.StatusCode, e.Message, e.URL)
}
