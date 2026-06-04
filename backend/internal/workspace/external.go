package workspace

import (
	"path/filepath"
	"strings"
)

// ContainsPath checks whether childPath is contained within parentPath.
// This is the Go equivalent of OpenCode's AppFileSystem.contains().
//
// It uses filepath.Rel to compute the relative path from parent to child.
// If the relative path starts with "..", the child is outside the parent.
func ContainsPath(parentPath, childPath string) bool {
	// Normalize both paths
	parentPath = filepath.Clean(parentPath)
	childPath = filepath.Clean(childPath)

	// If they are exactly the same, it's contained
	if parentPath == childPath {
		return true
	}

	// Compute relative path from parent to child
	rel, err := filepath.Rel(parentPath, childPath)
	if err != nil {
		return false
	}

	// Normalize to forward slashes for consistent checking
	rel = filepath.ToSlash(rel)

	// If the relative path starts with "..", the child escapes the parent
	return !strings.HasPrefix(rel, "..")
}

// IsExternalPath checks whether the given path is outside the workspace root.
// Returns true if the path resolves to a location outside the workspace boundary.
func IsExternalPath(ws *Workspace, path string) bool {
	if ws == nil {
		return false
	}

	// Resolve the path to absolute
	absPath := path
	if !filepath.IsAbs(path) {
		absPath = filepath.Join(ws.Root(), path)
	}

	return !ContainsPath(ws.Root(), absPath)
}
