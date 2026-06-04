package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ProtectedNames returns the set of directory basenames that are considered
// protected on the current platform. Access to these directories is blocked
// to prevent the AI from reading or modifying sensitive user data.
//
// Referenced from OpenCode's packages/opencode/src/file/protected.ts.
func ProtectedNames() map[string]bool {
	switch runtime.GOOS {
	case "windows":
		return map[string]bool{
			"AppData":  true,
			"Desktop":  true,
			"Documents": true,
			"Downloads": true,
			"Pictures":  true,
			"Music":     true,
			"Videos":    true,
			"OneDrive":  true,
		}
	case "darwin":
		return map[string]bool{
			"Documents": true,
			"Pictures":  true,
			"Music":     true,
			"Movies":    true,
			"Downloads": true,
			"Desktop":   true,
			"Public":    true,
			"Library":   true,
		}
	default: // Linux and other Unix
		return map[string]bool{
			"Documents": true,
			"Downloads": true,
			"Pictures":  true,
			"Music":     true,
			"Videos":    true,
			"Desktop":   true,
		}
	}
}

// ProtectedPaths returns the absolute paths of protected directories under the
// current user's home directory. These paths are resolved at init time.
func ProtectedPaths() []string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil
	}

	names := ProtectedNames()
	paths := make([]string, 0, len(names))
	for name := range names {
		paths = append(paths, filepath.Join(homeDir, name))
	}
	return paths
}

// IsProtectedPath checks whether the given path falls within a protected
// directory. It resolves symlinks and normalizes the path before comparing
// against the protected directory list.
func IsProtectedPath(p string) bool {
	// Normalize the path
	absPath, err := filepath.Abs(p)
	if err != nil {
		absPath = p
	}

	// Resolve symlinks if possible
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}

	// Normalize separators for comparison
	absPath = filepath.Clean(absPath)

	protectedPaths := ProtectedPaths()
	homeDir, _ := os.UserHomeDir()

	for _, protected := range protectedPaths {
		protected = filepath.Clean(protected)

		// Check if the path is within a protected directory
		// The path must be a subdirectory of the protected path
		rel, err := filepath.Rel(protected, absPath)
		if err != nil {
			continue
		}
		// If the relative path does NOT start with "..", the path is inside
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "..") && rel != "." {
			// But skip if the protected dir IS the home dir itself
			if homeDir != "" && absPath == homeDir {
				continue
			}
			return true
		}
	}

	// On Windows, also check for direct system paths
	if runtime.GOOS == "windows" {
		// Block access to C:\Windows, C:\Program Files, etc.
		upper := strings.ToUpper(absPath)
		sysDirs := []string{`C:\WINDOWS`, `C:\PROGRAM FILES`, `C:\PROGRAM FILES (X86)`}
		for _, sysDir := range sysDirs {
			if strings.HasPrefix(upper, sysDir) {
				return true
			}
		}
	}

	return false
}
