package workspace

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/super-individual/backend/internal/filetype"
)

const (
	// MaxFileSize is the maximum size of a single file that can be read (1 MB).
	MaxFileSize int64 = 1 * 1024 * 1024

	// DefaultBudget is the default total size budget for reading multiple files (2 MB).
	DefaultBudget int64 = 2 * 1024 * 1024
)

// DefaultIgnorePatterns lists directory and file patterns to skip when walking the workspace.
var DefaultIgnorePatterns = []string{
	"node_modules",
	".git",
	"dist",
	"build",
	"__pycache__",
	".DS_Store",
	".svn",
	".hg",
	".idea",
	".vscode",
	"vendor",
	"target",
	".gradle",
	".cache",
	"*.pyc",
	"*.class",
	"*.o",
	"*.a",
	"*.so",
}

// FileInfo holds metadata about a file in the workspace.
type FileInfo struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

// ReadResult holds the content of a file read from the workspace.
type ReadResult struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Size    int64  `json:"size"`
	Error   string `json:"error,omitempty"`
}

// Workspace manages file operations on a target project directory.
type Workspace struct {
	root    string
	ignore  map[string]bool
	maxSize int64
	checker *Checker // permission rule evaluator (may be nil)
}

// Root returns the absolute path of the workspace root directory.
func (w *Workspace) Root() string {
	return w.root
}

// New creates a new Workspace rooted at the given directory path.
// It validates that the path exists and is a directory.
func New(root string) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("workspace: resolve path: %w", err)
	}
	// Resolve symlinks so all subsequent path comparisons use a single
	// canonical form (e.g. /private/tmp instead of /tmp on macOS).
	if resolved, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		abs = resolved
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace: stat %s: %w", abs, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace: %s is not a directory", abs)
	}
	return &Workspace{
		root:    abs,
		ignore:  make(map[string]bool),
		maxSize: MaxFileSize,
	}, nil
}

// NewWithIgnore creates a new Workspace with additional ignore patterns.
func NewWithIgnore(root string, extraIgnore []string) (*Workspace, error) {
	w, err := New(root)
	if err != nil {
		return nil, err
	}
	for _, pattern := range extraIgnore {
		w.ignore[pattern] = true
	}
	return w, nil
}

// SetMaxSize sets the maximum size for a single file read.
func (w *Workspace) SetMaxSize(max int64) {
	w.maxSize = max
}

// RootPath returns the absolute root path of the workspace.
func (w *Workspace) RootPath() string {
	return w.root
}

// PermissionChecker returns the permission checker for this workspace.
// If no checker is set, returns a default checker that allows everything.
func (w *Workspace) PermissionChecker() *Checker {
	if w.checker == nil {
		w.checker = NewChecker(w.root, nil, ActionAllow)
	}
	return w.checker
}

// SetPermissionChecker sets the permission checker for this workspace.
func (w *Workspace) SetPermissionChecker(c *Checker) {
	w.checker = c
}

// SafePath validates and returns the absolute path for a relative path within the workspace.
// It prevents path traversal attacks by ensuring the resolved path stays within the workspace root.
func (w *Workspace) SafePath(relPath string) (string, error) {
	// Clean the relative path to remove any ../ components
	cleanRel := filepath.Clean(relPath)

	// Reject paths that try to go above the root
	if cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path traversal detected: %q", relPath)
	}

	// Build the absolute path
	absPath := filepath.Join(w.root, cleanRel)

	// Resolve symlinks and get the real absolute path
	resolvedRoot, err := filepath.EvalSymlinks(w.root)
	if err != nil {
		// If the root doesn't resolve, just use the cleaned version
		resolvedRoot = w.root
	}
	resolvedPath := absPath
	if fi, err := os.Lstat(absPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			resolvedPath, err = filepath.EvalSymlinks(absPath)
			if err != nil {
				return "", fmt.Errorf("failed to resolve symlink: %w", err)
			}
		}
	}

	// Verify the resolved path is within the workspace root
	if !strings.HasPrefix(resolvedPath, resolvedRoot+string(os.PathSeparator)) && resolvedPath != resolvedRoot {
		return "", fmt.Errorf("path escapes workspace root: %q resolves to %q", relPath, resolvedPath)
	}

	return absPath, nil
}

// shouldIgnore returns true if the given file or directory name should be skipped.
func (w *Workspace) shouldIgnore(name string) bool {
	if w.ignore[name] {
		return true
	}
	for _, pattern := range DefaultIgnorePatterns {
		if matched, _ := filepath.Match(pattern, name); matched {
			return true
		}
	}
	return false
}

// ListFiles walks the workspace tree and returns all files and directories that pass the ignore filters.
func (w *Workspace) ListFiles() ([]FileInfo, error) {
	var files []FileInfo

	err := filepath.WalkDir(w.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip errors, continue walking
		}

		relPath, err := filepath.Rel(w.root, path)
		if err != nil {
			return nil
		}

		// Skip the root itself
		if relPath == "." {
			return nil
		}

		// Check ignore patterns on the current directory/file name
		if w.shouldIgnore(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		files = append(files, FileInfo{
			Path:  relPath,
			Name:  d.Name(),
			Size:  info.Size(),
			IsDir: d.IsDir(),
		})

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("error walking workspace: %w", err)
	}

	return files, nil
}

// ReadFile reads the content of a single file from the workspace.
// The path must be relative to the workspace root.
func (w *Workspace) ReadFile(relPath string) (*ReadResult, error) {
	absPath, err := w.SafePath(relPath)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file %q: %w", relPath, err)
	}

	if info.IsDir() {
		return nil, fmt.Errorf("path %q is a directory, not a file", relPath)
	}

	if info.Size() > w.maxSize {
		return nil, fmt.Errorf("file %q is too large (%d bytes, max %d)", relPath, info.Size(), w.maxSize)
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %q: %w", relPath, err)
	}

	// Binary file detection via content sampling
	if filetype.IsBinaryContent(data) {
		return &ReadResult{
			Path:    relPath,
			Content: "[binary file]",
			Size:    info.Size(),
		}, nil
	}

	// BOM handling: strip UTF-8 BOM if present
	content := string(data)
	_, cleanContent := filetype.SplitBOM(content)

	return &ReadResult{
		Path:    relPath,
		Content: cleanContent,
		Size:    info.Size(),
	}, nil
}

// WriteFile safely writes content to a file within the workspace.
// It creates parent directories as needed and validates the path for traversal attacks.
func (w *Workspace) WriteFile(relPath string, content []byte) error {
	absPath, err := w.SafePath(relPath)
	if err != nil {
		return err
	}

	// Create parent directories if they don't exist
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directories for %q: %w", relPath, err)
	}

	// Preserve BOM: if the existing file has a UTF-8 BOM, keep it
	if filetype.HasBOM(absPath) {
		content = []byte(filetype.JoinBOM(string(content), true))
	}

	// Write to a temporary file first, then rename for atomicity
	tmpPath := absPath + ".tmp"
	if err := os.WriteFile(tmpPath, content, 0644); err != nil {
		return fmt.Errorf("failed to write file %q: %w", relPath, err)
	}

	// Rename is atomic on most filesystems
	if err := os.Rename(tmpPath, absPath); err != nil {
		// Clean up the temp file on rename failure
		os.Remove(tmpPath)
		return fmt.Errorf("failed to commit file %q: %w", relPath, err)
	}

	return nil
}

// FileTree returns a compact string representation of the file tree.
// Only files are listed (not directories), one per line, sorted alphabetically.
func (w *Workspace) FileTree() (string, error) {
	files, err := w.ListFiles()
	if err != nil {
		return "", err
	}

	var lines []string
	for _, f := range files {
		if f.IsDir {
			continue
		}
		lines = append(lines, f.Path)
	}

	sort.Strings(lines)
	return strings.Join(lines, "\n"), nil
}

// FileTreeWithSizes returns a compact string with file paths and their sizes.
func (w *Workspace) FileTreeWithSizes() (string, error) {
	files, err := w.ListFiles()
	if err != nil {
		return "", err
	}

	var lines []string
	for _, f := range files {
		if f.IsDir {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s (%d bytes)", f.Path, f.Size))
	}

	sort.Strings(lines)
	return strings.Join(lines, "\n"), nil
}

// ReadMultipleFiles reads multiple files up to a total size budget.
// Files are read in the order given. If reading a file would exceed the budget,
// it is skipped. The budget is in bytes; use DefaultBudget for the default.
func (w *Workspace) ReadMultipleFiles(relPaths []string, budget int64) []*ReadResult {
	if budget <= 0 {
		budget = DefaultBudget
	}

	results := make([]*ReadResult, 0, len(relPaths))
	var totalSize int64

	for _, relPath := range relPaths {
		result, err := w.ReadFile(relPath)
		if err != nil {
			results = append(results, &ReadResult{
				Path:  relPath,
				Error: err.Error(),
			})
			continue
		}

		if totalSize+result.Size > budget {
			results = append(results, &ReadResult{
				Path:  relPath,
				Error: fmt.Sprintf("skipped: would exceed budget (%d/%d bytes)", totalSize+result.Size, budget),
			})
			continue
		}

		totalSize += result.Size
		results = append(results, result)
	}

	return results
}

// ReadFilesForContext reads files for LLM context within a size budget.
// It walks the workspace, filters by extensions, and reads files until the budget is exhausted.
// Returns the concatenated file contents with path headers, suitable for an LLM prompt.
func (w *Workspace) ReadFilesForContext(extensions []string, budget int64) (string, error) {
	if budget <= 0 {
		budget = DefaultBudget
	}

	files, err := w.ListFiles()
	if err != nil {
		return "", err
	}

	// Build extension filter set
	extSet := make(map[string]bool)
	for _, ext := range extensions {
		extSet[strings.ToLower(ext)] = true
	}

	var sb strings.Builder
	var totalSize int64

	// Sort files by size (smallest first) to maximize file count within budget
	sort.Slice(files, func(i, j int) bool {
		return files[i].Size < files[j].Size
	})

	for _, f := range files {
		if f.IsDir {
			continue
		}

		// Apply extension filter if specified
		if len(extSet) > 0 {
			ext := strings.ToLower(filepath.Ext(f.Path))
			if !extSet[ext] {
				continue
			}
		}

		// Skip files that individually exceed the max size
		if f.Size > w.maxSize {
			continue
		}

		// Check budget
		if totalSize+f.Size > budget {
			continue
		}

		result, err := w.ReadFile(f.Path)
		if err != nil {
			continue
		}

		fmt.Fprintf(&sb, "--- %s ---\n", f.Path)
		sb.WriteString(result.Content)
		sb.WriteString("\n\n")

		totalSize += f.Size
	}

	return sb.String(), nil
}

// Exists checks whether a file or directory exists at the given relative path.
func (w *Workspace) Exists(relPath string) bool {
	absPath, err := w.SafePath(relPath)
	if err != nil {
		return false
	}
	_, err = os.Stat(absPath)
	return err == nil
}

// Delete removes a file from the workspace.
func (w *Workspace) Delete(relPath string) error {
	absPath, err := w.SafePath(relPath)
	if err != nil {
		return err
	}

	if err := os.Remove(absPath); err != nil {
		return fmt.Errorf("failed to delete file %q: %w", relPath, err)
	}

	return nil
}

// MkdirAll creates a directory and all parent directories within the workspace.
func (w *Workspace) MkdirAll(relPath string) error {
	absPath, err := w.SafePath(relPath)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(absPath, 0755); err != nil {
		return fmt.Errorf("failed to create directory %q: %w", relPath, err)
	}

	return nil
}
