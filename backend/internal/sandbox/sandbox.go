package sandbox

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/super-individual/backend/internal/workspace"
)

// skipDirs are directories that should not be copied into sandboxes.
var skipDirs = map[string]bool{
	"node_modules": true,
	"dist":         true,
	"build":        true,
	".cache":       true,
	".DS_Store":    true,
}

// Manager manages per-pipeline sandbox directories.
// Each pipeline gets its own copy of the template project directory.
type Manager struct {
	templateDir string // Conduit template repo path
	sandboxDir  string // Root dir for all sandboxes
}

// New creates a new sandbox Manager.
func New(templateDir, sandboxDir string) (*Manager, error) {
	absTemplate, err := filepath.Abs(templateDir)
	if err != nil {
		return nil, fmt.Errorf("sandbox: resolve template dir: %w", err)
	}
	absSandbox, err := filepath.Abs(sandboxDir)
	if err != nil {
		return nil, fmt.Errorf("sandbox: resolve sandbox dir: %w", err)
	}
	return &Manager{
		templateDir: absTemplate,
		sandboxDir:  absSandbox,
	}, nil
}

// Create copies the template directory into a sandbox for the given pipeline.
// Returns a Workspace instance rooted at the new sandbox.
func (m *Manager) Create(pipelineID string) (*workspace.Workspace, error) {
	target := m.sandboxPath(pipelineID)

	if _, err := os.Stat(target); err == nil {
		// Sandbox already exists, return it
		return workspace.New(target)
	}

	if err := os.MkdirAll(target, 0755); err != nil {
		return nil, fmt.Errorf("sandbox: create sandbox dir: %w", err)
	}

	if err := copyDir(m.templateDir, target); err != nil {
		return nil, fmt.Errorf("sandbox: copy template: %w", err)
	}

	if err := ensureGitRepo(target); err != nil {
		return nil, fmt.Errorf("sandbox: prepare git repo: %w", err)
	}

	return workspace.New(target)
}

// CreateFrom copies from an arbitrary source directory into a sandbox for the given pipeline.
func (m *Manager) CreateFrom(pipelineID string, templatePath string) (*workspace.Workspace, error) {
	target := m.sandboxPath(pipelineID)

	if _, err := os.Stat(target); err == nil {
		return workspace.New(target)
	}

	if err := os.MkdirAll(target, 0755); err != nil {
		return nil, fmt.Errorf("sandbox: create sandbox dir: %w", err)
	}

	if err := copyDir(templatePath, target); err != nil {
		return nil, fmt.Errorf("sandbox: copy template: %w", err)
	}

	if err := ensureGitRepo(target); err != nil {
		return nil, fmt.Errorf("sandbox: prepare git repo: %w", err)
	}

	return workspace.New(target)
}

// Get returns the Workspace for an existing sandbox.
func (m *Manager) Get(pipelineID string) (*workspace.Workspace, error) {
	target := m.sandboxPath(pipelineID)
	info, err := os.Stat(target)
	if err != nil {
		return nil, fmt.Errorf("sandbox not found for pipeline %s: %w", pipelineID, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("sandbox path is not a directory: %s", target)
	}
	return workspace.New(target)
}

// Remove deletes the sandbox directory for a pipeline.
func (m *Manager) Remove(pipelineID string) error {
	target := m.sandboxPath(pipelineID)
	return os.RemoveAll(target)
}

// Exists checks whether a sandbox exists for the pipeline.
func (m *Manager) Exists(pipelineID string) bool {
	target := m.sandboxPath(pipelineID)
	_, err := os.Stat(target)
	return err == nil
}

// sandboxPath returns the absolute path for a pipeline's sandbox.
func (m *Manager) sandboxPath(pipelineID string) string {
	return filepath.Join(m.sandboxDir, pipelineID)
}

// copyDir recursively copies a directory, skipping entries in skipDirs.
func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		// Skip the root
		if relPath == "." {
			return nil
		}

		// Check skip patterns on the first path component
		parts := strings.SplitN(relPath, string(filepath.Separator), 2)
		if skipDirs[parts[0]] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		targetPath := filepath.Join(dst, relPath)

		// Use Stat to get accurate file type info (handles symlinks correctly)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}

		if info.IsDir() {
			return os.MkdirAll(targetPath, 0755)
		}

		return copyFile(path, targetPath)
	})
}

// copyFile copies a single file.
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	info, err := srcFile.Stat()
	if err != nil {
		return err
	}
	return dstFile.Chmod(info.Mode())
}

// ensureGitRepo preserves copied git metadata when the source was a real repo,
// otherwise initializes a local repo so the deploy stage can still stage/commit.
func ensureGitRepo(dir string) error {
	if info, err := os.Stat(filepath.Join(dir, ".git")); err == nil && info.IsDir() {
		return gitConfigureIdentity(dir)
	}
	return gitInit(dir)
}

func gitConfigureIdentity(dir string) error {
	cmd := exec.Command("git", "config", "user.email", "sandbox@super-individual.local")
	cmd.Dir = dir
	_ = cmd.Run()
	cmd = exec.Command("git", "config", "user.name", "Sandbox")
	cmd.Dir = dir
	_ = cmd.Run()
	return nil
}

// gitInit initializes a git repo and makes an initial commit so deploy can use git commands.
// Uses --allow-empty so it succeeds even when the sandbox directory has no files yet.
func gitInit(dir string) error {
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %w: %s", err, string(out))
	}

	// Set local user identity so commit succeeds even without global git config.
	_ = gitConfigureIdentity(dir)

	cmd = exec.Command("git", "add", "-A")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git add: %w: %s", err, string(out))
	}

	cmd = exec.Command("git", "commit", "--allow-empty", "-m", "Initial commit (sandbox)")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %w: %s", err, string(out))
	}
	return nil
}
