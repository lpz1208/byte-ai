package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/super-individual/backend/internal/permission"
	"github.com/super-individual/backend/internal/toolutil"
	"github.com/super-individual/backend/internal/workspace"
)

// RepoOverviewParams defines the parameters for the repo_overview tool.
type RepoOverviewParams struct {
	Path       string `json:"path"`
	Depth      int    `json:"depth"`
	MaxEntries int    `json:"maxEntries"`
}

// RepoOverviewTool generates a structured overview of the project.
type RepoOverviewTool struct {
	workspace   *workspace.Workspace
	permHandler *permission.Handler
}

// NewRepoOverviewTool creates a new RepoOverviewTool.
func NewRepoOverviewTool(ws *workspace.Workspace, permHandler *permission.Handler) *RepoOverviewTool {
	return &RepoOverviewTool{workspace: ws, permHandler: permHandler}
}

// Info returns the tool's metadata.
func (t *RepoOverviewTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "repo_overview",
		Desc: "Generates a structured overview of the project: directory tree, ecosystem, entrypoints, and git info.\n" +
			"- Use this FIRST to understand a project before reading specific files.\n" +
			"- Returns a markdown summary including: directory structure (depth 3), detected languages/frameworks,\n" +
			"  package manager, entrypoints, and current git branch.\n" +
			"- Optionally specify a subdirectory path and depth (1-6, default 3).",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"path": {
				Type: "string",
				Desc: "Subdirectory to inspect (defaults to workspace root)",
			},
			"depth": {
				Type: "integer",
				Desc: "Maximum directory depth (1-6, default 3)",
			},
			"maxEntries": {
				Type: "integer",
				Desc: "Maximum number of entries in the tree (default 200)",
			},
		}),
	}, nil
}

// InvokableRun executes the repo_overview operation.
func (t *RepoOverviewTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var params RepoOverviewParams
	if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
		return "", fmt.Errorf("failed to parse repo_overview params: %w", err)
	}

	// Resolve target directory.
	targetDir := ""
	if t.workspace != nil {
		targetDir = t.workspace.Root()
	}
	if params.Path != "" {
		if filepath.IsAbs(params.Path) {
			targetDir = params.Path
		} else if t.workspace != nil {
			targetDir = filepath.Join(t.workspace.Root(), params.Path)
		}
	}
	if targetDir == "" {
		return "", fmt.Errorf("no workspace or path specified")
	}

	// ── Permission checks ──
	if t.workspace != nil {
		if workspace.IsProtectedPath(targetDir) {
			return "", fmt.Errorf("permission denied: %q is in a protected system directory", targetDir)
		}
		if workspace.IsExternalPath(t.workspace, targetDir) {
			if err := t.requestPermission(ctx, "external_directory", targetDir,
				fmt.Sprintf("Generate repo overview for %s", targetDir)); err != nil {
				return "", err
			}
		}
	}

	depth := params.Depth
	if depth <= 0 || depth > 6 {
		depth = 3
	}
	maxEntries := params.MaxEntries
	if maxEntries <= 0 {
		maxEntries = 200
	}

	// Build the overview.
	var sb strings.Builder
	projectName := filepath.Base(targetDir)
	sb.WriteString(fmt.Sprintf("## Project Overview: %s\n\n", projectName))

	// Ecosystem detection.
	ecosystems, pkgManager := detectEcosystem(targetDir)
	if len(ecosystems) > 0 {
		sb.WriteString(fmt.Sprintf("**Ecosystems**: %s", strings.Join(ecosystems, ", ")))
		if pkgManager != "" {
			sb.WriteString(fmt.Sprintf(" | **Package Manager**: %s", pkgManager))
		}
	}

	// Git info.
	branch, head := gitInfo(targetDir)
	if branch != "" || head != "" {
		if len(ecosystems) > 0 {
			sb.WriteString(" | ")
		}
		if branch != "" {
			sb.WriteString(fmt.Sprintf("**Branch**: %s", branch))
		}
		if head != "" {
			if branch != "" {
				sb.WriteString(" ")
			}
			sb.WriteString(fmt.Sprintf("(%s)", head))
		}
	}
	if len(ecosystems) > 0 || branch != "" {
		sb.WriteString("\n\n")
	}

	// Directory structure.
	tree, truncated := buildDirectoryTree(targetDir, depth, maxEntries)
	sb.WriteString("### Directory Structure\n```\n")
	sb.WriteString(tree)
	sb.WriteString("\n```\n")
	if truncated {
		sb.WriteString("*(Structure truncated)*\n")
	}

	// Entrypoints.
	entrypoints := detectEntrypoints(targetDir)
	if len(entrypoints) > 0 {
		sb.WriteString("\n### Entrypoints\n")
		for _, ep := range entrypoints {
			sb.WriteString(fmt.Sprintf("- `%s`\n", ep))
		}
	}

	result := sb.String()

	// Apply unified truncation.
	wsRoot := ""
	if t.workspace != nil {
		wsRoot = t.workspace.Root()
	}
	result = toolutil.TruncateOutput(result, wsRoot)

	return result, nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

var ignoredDirs = map[string]bool{
	".git": true, "node_modules": true, "__pycache__": true, ".venv": true,
	"dist": true, "build": true, ".next": true, "target": true, "vendor": true,
	".cache": true, ".byte-ai": true,
}

// buildDirectoryTree generates a text tree of the directory structure.
func buildDirectoryTree(root string, maxDepth, maxEntries int) (string, bool) {
	var lines []string
	truncated := false

	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}

		// Skip root itself.
		if rel == "." {
			return nil
		}

		// Check depth.
		depth := strings.Count(rel, string(filepath.Separator))
		if depth >= maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip ignored directories.
		if d.IsDir() && ignoredDirs[d.Name()] {
			return filepath.SkipDir
		}

		// Check entry limit.
		if len(lines) >= maxEntries {
			truncated = true
			return fmt.Errorf("max entries reached")
		}

		// Format entry.
		indent := strings.Repeat("  ", depth)
		name := d.Name()
		if d.IsDir() {
			lines = append(lines, fmt.Sprintf("%s├── %s/", indent, name))
		} else {
			lines = append(lines, fmt.Sprintf("%s├── %s", indent, name))
		}
		return nil
	})

	return strings.Join(lines, "\n"), truncated
}

// detectEcosystem checks for marker files and returns ecosystems and package manager.
func detectEcosystem(root string) ([]string, string) {
	var ecosystems []string
	pkgManager := ""

	entries, err := os.ReadDir(root)
	if err != nil {
		return ecosystems, pkgManager
	}

	fileSet := make(map[string]bool)
	for _, e := range entries {
		fileSet[e.Name()] = true
	}

	// Go
	if fileSet["go.mod"] {
		ecosystems = append(ecosystems, "Go")
		pkgManager = "Go Modules"
	}

	// Node.js
	if fileSet["package.json"] {
		ecosystems = append(ecosystems, "Node.js")
		if fileSet["bun.lock"] || fileSet["bun.lockb"] {
			pkgManager = "bun"
		} else if fileSet["pnpm-lock.yaml"] {
			pkgManager = "pnpm"
		} else if fileSet["yarn.lock"] {
			pkgManager = "yarn"
		} else if fileSet["package-lock.json"] {
			pkgManager = "npm"
		}
	}

	// Python
	if fileSet["requirements.txt"] || fileSet["pyproject.toml"] || fileSet["setup.py"] {
		ecosystems = append(ecosystems, "Python")
		if fileSet["poetry.lock"] {
			pkgManager = "poetry"
		} else if fileSet["Pipfile"] {
			pkgManager = "pipenv"
		} else if pkgManager == "" {
			pkgManager = "pip"
		}
	}

	// Rust
	if fileSet["Cargo.toml"] {
		ecosystems = append(ecosystems, "Rust")
		if pkgManager == "" {
			pkgManager = "cargo"
		}
	}

	// Java
	if fileSet["pom.xml"] || fileSet["build.gradle"] || fileSet["build.gradle.kts"] {
		ecosystems = append(ecosystems, "Java/Kotlin")
		if pkgManager == "" {
			pkgManager = "gradle"
		}
	}

	return ecosystems, pkgManager
}

// detectEntrypoints looks for common entry files.
func detectEntrypoints(root string) []string {
	candidates := []string{
		"main.go", "cmd/main.go",
		"index.ts", "index.js", "index.mjs",
		"src/index.ts", "src/index.tsx", "src/index.js",
		"src/main.ts", "src/main.js",
		"main.py", "app.py", "manage.py",
		"src/lib.rs",
	}

	// Add cmd/*/main.go pattern.
	if entries, err := os.ReadDir(filepath.Join(root, "cmd")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				p := filepath.Join("cmd", e.Name(), "main.go")
				candidates = append(candidates, p)
			}
		}
	}

	var found []string
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(root, c)); err == nil {
			found = append(found, c)
		}
	}
	return found
}

// gitInfo returns the current branch and short HEAD commit.
func gitInfo(dir string) (branch, head string) {
	// Branch
	branchCmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	branchCmd.Dir = dir
	if out, err := branchCmd.Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}

	// HEAD
	headCmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	headCmd.Dir = dir
	if out, err := headCmd.Output(); err == nil {
		head = strings.TrimSpace(string(out))
	}

	return branch, head
}

// requestPermission sends a permission request and blocks until resolved.
func (t *RepoOverviewTool) requestPermission(ctx context.Context, perm, filePath, operation string) error {
	if t.permHandler == nil {
		return nil
	}
	pipelineID, _ := ctx.Value(PipelineIDKey).(string)
	_, err := t.permHandler.RequestPermission(ctx, &permission.Request{
		Permission: perm,
		FilePath:   filePath,
		Operation:  operation,
		PipelineID: pipelineID,
	})
	return err
}
