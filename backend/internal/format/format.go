// Package format provides automatic code formatting after file writes.
// It mirrors OpenCode's format system: after writing a file, the
// appropriate formatter is detected and run in-place. If formatting
// changes the file, the file is re-read so subsequent operations see
// the formatted content.
//
// Supported formatters:
//   - Go:       gofmt -w
//   - TS/JS:    prettier --write (falls back to biome check --write)
//   - Python:   ruff format
//   - Rust:     rustfmt
//   - JSON/YAML: prettier --write
//   - Shell:    shfmt -w
package format

import (
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
)

// Formatter describes a code formatter command.
type Formatter struct {
	Name       string   // human-readable name
	Extensions []string // file extensions this formatter handles
	Cmd        string   // the command to find in PATH
	Args       []string // args format: use "$FILE" as placeholder for the file path
}

// builtinFormatters lists all supported formatters in priority order.
// First matching formatter wins per file.
var builtinFormatters = []Formatter{
	{Name: "gofmt", Extensions: []string{".go"}, Cmd: "gofmt", Args: []string{"-w", "$FILE"}},
	{Name: "prettier", Extensions: []string{".ts", ".tsx", ".js", ".jsx", ".json", ".yaml", ".yml", ".css", ".html", ".md"}, Cmd: "prettier", Args: []string{"--write", "$FILE"}},
	{Name: "biome", Extensions: []string{".ts", ".tsx", ".js", ".jsx", ".json"}, Cmd: "biome", Args: []string{"check", "--write", "$FILE"}},
	{Name: "ruff", Extensions: []string{".py"}, Cmd: "ruff", Args: []string{"format", "$FILE"}},
	{Name: "rustfmt", Extensions: []string{".rs"}, Cmd: "rustfmt", Args: []string{"$FILE"}},
	{Name: "shfmt", Extensions: []string{".sh", ".bash"}, Cmd: "shfmt", Args: []string{"-w", "$FILE"}},
}

// File runs the appropriate formatter on a file. Returns true if any
// formatter ran, false if no formatter was found for this file type.
// A formatter that runs but fails (tool not installed, parse error, etc.)
// returns false — we don't want to block work on formatting failures.
func File(filePath string) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == "" {
		return false
	}

	for _, f := range builtinFormatters {
		for _, e := range f.Extensions {
			if e == ext {
				if runFormatter(f, filePath) {
					log.Printf("[Format] %s formatted %s", f.Name, filePath)
					return true
				}
			}
		}
	}
	return false
}

// FileWithOutput runs the appropriate formatter on a file and returns
// any formatted output or error messages. This is used for feeding
// formatting feedback to the AI model.
func FileWithOutput(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == "" {
		return ""
	}

	for _, f := range builtinFormatters {
		for _, e := range f.Extensions {
			if e == ext {
				return runFormatterWithOutput(f, filePath)
			}
		}
	}
	return ""
}

func runFormatter(f Formatter, filePath string) bool {
	// Build the command, replacing $FILE with the actual path
	args := make([]string, len(f.Args))
	for i, a := range f.Args {
		if a == "$FILE" {
			args[i] = filePath
		} else {
			args[i] = a
		}
	}

	cmd := exec.Command(f.Cmd, args...)
	// Ignore stdout/stderr — format silently
	if err := cmd.Run(); err != nil {
		// Formatter not installed or file has parse errors — not a blocking issue
		return false
	}
	return true
}

func runFormatterWithOutput(f Formatter, filePath string) string {
	args := make([]string, len(f.Args))
	for i, a := range f.Args {
		if a == "$FILE" {
			args[i] = filePath
		} else {
			args[i] = a
		}
	}

	cmd := exec.Command(f.Cmd, args...)
	out, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(out))
	if err != nil {
		if result != "" {
			return fmt.Sprintf("<format-error file=\"%s\" tool=\"%s\">\n%s\n</format-error>",
				filePath, f.Name, result)
		}
		return ""
	}
	return ""
}

// IsAvailable checks if the given formatter is installed and usable.
func IsAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// DetectFormatter returns the formatter name for a given file extension,
// or empty string if no formatter is configured.
func DetectFormatter(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	for _, f := range builtinFormatters {
		for _, e := range f.Extensions {
			if e == ext {
				return f.Name
			}
		}
	}
	return ""
}
