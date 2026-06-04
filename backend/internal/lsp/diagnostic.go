package lsp

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Diagnostic represents a single LSP diagnostic issue.
type Diagnostic struct {
	Severity string // "ERROR", "WARN"
	Line     int
	Column   int
	Message  string
	File     string
}

// CheckAfterWrite runs language-specific diagnostics on a file after it's been
// written. It detects the language from the file extension and invokes the
// appropriate tool.
//
// Supported languages and their tools:
//   - Go: "gopls check <file>"
//   - TypeScript/JavaScript: "npx tsc --noEmit" (project-level)
//   - Python: "python -m py_compile <file>" or "ruff check <file>"
//   - Rust: "rustc --check <file>" or "cargo check"
//
// If no suitable tool is found, returns nil (no diagnostics, no error).
func CheckAfterWrite(filePath string) ([]Diagnostic, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".go":
		return checkGo(filePath)
	case ".ts", ".tsx", ".js", ".jsx":
		return checkTypeScript(filePath)
	case ".py":
		return checkPython(filePath)
	case ".rs":
		return checkRust(filePath)
	default:
		// No diagnostic tool available for this language
		return nil, nil
	}
}

// FormatDiagnostics formats diagnostics into a string suitable for AI consumption.
// Only severity-1 (ERROR) diagnostics are reported, capped at 20 per file.
// Format matches OpenCode's diagnostic report pattern:
//
//	<diagnostics file="path/to/file.go">
//	ERROR [12:5] undefined variable foo
//	ERROR [15:3] type mismatch
//	</diagnostics>
func FormatDiagnostics(diags []Diagnostic) string {
	if len(diags) == 0 {
		return ""
	}

	// Filter to errors only
	var errors []Diagnostic
	for _, d := range diags {
		if d.Severity == "ERROR" {
			errors = append(errors, d)
		}
	}
	if len(errors) == 0 {
		return ""
	}

	// Cap at 20
	const maxPerFile = 20
	limited := errors
	more := ""
	if len(errors) > maxPerFile {
		limited = errors[:maxPerFile]
		more = fmt.Sprintf("\n... and %d more", len(errors)-maxPerFile)
	}

	var sb strings.Builder
	// Group by file
	byFile := make(map[string][]Diagnostic)
	currentFile := ""
	for _, d := range limited {
		file := d.File
		if file == "" {
			continue
		}
		if currentFile == "" {
			currentFile = file
		}
		byFile[file] = append(byFile[file], d)
	}

	for file, issues := range byFile {
		sb.WriteString(fmt.Sprintf("<diagnostics file=\"%s\">\n", file))
		for _, d := range issues {
			sb.WriteString(fmt.Sprintf("%s [%d:%d] %s\n", d.Severity, d.Line, d.Column, d.Message))
		}
		sb.WriteString("</diagnostics>")
		sb.WriteString(more)
	}
	return sb.String()
}

// ─── Language-specific checkers ───

// gopls output line: file.go:12:5: undefined variable foo
var goDiagnosticRe = regexp.MustCompile(`^(.+?):(\d+):(\d+):\s*(.+)$`)

func checkGo(filePath string) ([]Diagnostic, error) {
	// Try gopls first
	out, err := runCmd("gopls", "check", filePath)
	if err != nil {
		// gopls not available or error; that's fine, skip diagnostics
		return nil, nil
	}
	return parseGoDiagnostics(out, filePath), nil
}

func parseGoDiagnostics(output, filePath string) []Diagnostic {
	var diags []Diagnostic
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := goDiagnosticRe.FindStringSubmatch(line)
		if len(matches) >= 5 {
			diags = append(diags, Diagnostic{
				Severity: "ERROR",
				Line:     parseInt(matches[2]),
				Column:   parseInt(matches[3]),
				Message:  strings.TrimSpace(matches[4]),
				File:     filePath,
			})
		}
	}
	return diags
}

func checkTypeScript(filePath string) ([]Diagnostic, error) {
	// Try npx tsc --noEmit from the project directory
	dir := filepath.Dir(filePath)
	out, err := runCmdInDir(dir, "npx", "tsc", "--noEmit", "--pretty", "false")
	if err != nil {
		// tsc may exit non-zero on errors, which is expected
		if out == "" {
			return nil, nil
		}
	}
	return parseTSCDiagnostics(out, filePath), nil
}

// tsc output line: src/file.ts(12,5): error TS2304: Cannot find name 'foo'.
var tscDiagnosticRe = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\):\s*(error|warning)\s+TS\d+:\s*(.+)$`)

func parseTSCDiagnostics(output, filePath string) []Diagnostic {
	var diags []Diagnostic
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := tscDiagnosticRe.FindStringSubmatch(line)
		if len(matches) >= 6 {
			severity := "ERROR"
			if matches[4] == "warning" {
				severity = "WARN"
			}
			diags = append(diags, Diagnostic{
				Severity: severity,
				Line:     parseInt(matches[2]),
				Column:   parseInt(matches[3]),
				Message:  strings.TrimSpace(matches[5]),
				File:     matches[1],
			})
		}
	}
	return diags
}

func checkPython(filePath string) ([]Diagnostic, error) {
	// Try py_compile first (syntax check only)
	out, err := runCmd("python", "-m", "py_compile", filePath)
	if err != nil && out != "" {
		// Syntax error output
		return parsePyCompileDiagnostics(out, filePath), nil
	}

	// Also try ruff if available (more comprehensive)
	out2, err2 := runCmd("ruff", "check", filePath, "--output-format", "text")
	if err2 == nil && out2 != "" {
		return parseRuffDiagnostics(out2, filePath), nil
	}
	return nil, nil
}

func parsePyCompileDiagnostics(output, filePath string) []Diagnostic {
	// Python syntax error: SyntaxError: invalid syntax (file.py, line 12)
	re := regexp.MustCompile(`(?i)(SyntaxError|IndentationError|TabError):\s*(.+?)\s*\(.*?,\s*line\s*(\d+)\)`)
	var diags []Diagnostic
	for _, line := range strings.Split(output, "\n") {
		matches := re.FindStringSubmatch(line)
		if len(matches) >= 4 {
			diags = append(diags, Diagnostic{
				Severity: "ERROR",
				Line:     parseInt(matches[3]),
				Column:   0,
				Message:  strings.TrimSpace(matches[2]),
				File:     filePath,
			})
		}
	}
	return diags
}

func parseRuffDiagnostics(output, filePath string) []Diagnostic {
	// ruff output: file.py:12:5: E501 Line too long
	re := regexp.MustCompile(`^(.+?):(\d+):(\d+):\s*(.+)$`)
	var diags []Diagnostic
	for _, line := range strings.Split(output, "\n") {
		matches := re.FindStringSubmatch(line)
		if len(matches) >= 5 {
			diags = append(diags, Diagnostic{
				Severity: "ERROR",
				Line:     parseInt(matches[2]),
				Column:   parseInt(matches[3]),
				Message:  strings.TrimSpace(matches[4]),
				File:     filePath,
			})
		}
	}
	return diags
}

func checkRust(filePath string) ([]Diagnostic, error) {
	out, err := runCmd("rustc", "--check", filePath)
	if err != nil && out != "" {
		return parseRustcDiagnostics(out, filePath), nil
	}
	return nil, nil
}

var rustcDiagnosticRe = regexp.MustCompile(`(?i)^error\[.*?\]:\s*(.+)$`)

func parseRustcDiagnostics(output, filePath string) []Diagnostic {
	var diags []Diagnostic
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		matches := rustcDiagnosticRe.FindStringSubmatch(line)
		if len(matches) >= 2 {
			diags = append(diags, Diagnostic{
				Severity: "ERROR",
				Line:     0, // Rust errors often span multiple lines, exact location hard to parse
				Column:   0,
				Message:  strings.TrimSpace(matches[1]),
				File:     filePath,
			})
		}
	}
	return diags
}

// ─── Helpers ───

func runCmd(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runCmdInDir(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func parseInt(s string) int {
	var n int
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}
