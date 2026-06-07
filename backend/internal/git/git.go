package git

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"

	"github.com/super-individual/backend/internal/workspace"
)

// Client is the top-level entry point for git operations.
// It wraps command execution with safety checks, logging, and structured errors.
// Not a pipeline stage — import and call from any stage or tool.
type Client struct {
	workingDir  string
	dryRun      bool
	githubToken string
	timeout     time.Duration
	allowForce  bool
}

// NewClient creates a git client rooted at workingDir.
func NewClient(workingDir string, opts ...Option) (*Client, error) {
	if workingDir == "" {
		return nil, fmt.Errorf("git: working directory is required")
	}
	c := &Client{
		workingDir: workingDir,
		timeout:    30 * time.Second,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// NewClientFromWorkspace creates a git client from a workspace.
func NewClientFromWorkspace(ws *workspace.Workspace, opts ...Option) (*Client, error) {
	if ws == nil {
		return nil, fmt.Errorf("git: workspace is nil")
	}
	return NewClient(ws.RootPath(), opts...)
}

// WorkingDir returns the client's working directory.
func (c *Client) WorkingDir() string { return c.workingDir }

// GitHubToken returns the configured GitHub token.
func (c *Client) GitHubToken() string { return c.githubToken }

// run executes a validated git command. This is the single execution chokepoint.
func (c *Client) run(ctx context.Context, args ...string) (string, string, error) {
	if len(args) == 0 {
		return "", "", fmt.Errorf("git: no subcommand provided")
	}

	// Safety validation.
	if err := validateCommand(args[0], args[1:], c.allowForce); err != nil {
		return "", "", err
	}

	// Dry-run mode: log and return without executing.
	if c.dryRun {
		log.Printf("[git:dry-run] git %v (in %s)", args, c.workingDir)
		return fmt.Sprintf("[dry-run] git %v", args), "", nil
	}

	// Apply timeout.
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = c.workingDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := stdout.String()
	errOut := stderr.String()

	if err != nil {
		// Build structured error.
		exitCode := -1
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return out, errOut, &Error{
			Subcommand: args[0],
			Args:       args[1:],
			WorkingDir: c.workingDir,
			Stdout:     out,
			Stderr:     errOut,
			ExitCode:   exitCode,
		}
	}

	return out, errOut, nil
}

// runCombined executes a git command and returns combined stdout+stderr.
func (c *Client) runCombined(ctx context.Context, args ...string) (string, error) {
	stdout, stderr, err := c.run(ctx, args...)
	return stdout + stderr, err
}
