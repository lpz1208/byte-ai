package toolutil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// MaxLines is the maximum number of lines to include in tool output.
	// Content exceeding this limit will be truncated with head+tail preservation.
	MaxLines = 2000

	// MaxBytes is the maximum byte size for tool output (50 KB).
	MaxBytes = 50 * 1024

	// TruncationSubDir is the subdirectory within the workspace where truncated
	// content is saved for later retrieval.
	TruncationSubDir = ".byte-ai/truncation"

	// MaxTruncationAge is how long truncated files are kept before cleanup.
	MaxTruncationAge = 7 * 24 * time.Hour
)

// TruncationResult holds the outcome of a truncation operation.
type TruncationResult struct {
	Preview   string // The truncated preview text
	Truncated bool   // Whether truncation occurred
	FilePath  string // Path where full content was saved (empty if not truncated)
	FullLines int    // Total lines in original content
	FullBytes int    // Total bytes in original content
}

// TruncateOutput applies line and byte limits to tool output.
// If the content exceeds limits, saves the full content to a file in the
// .byte-ai/truncation directory and returns a preview with a hint about
// how to access the full content.
//
// If workspaceRoot is empty, truncation still works but content is not saved
// to disk (only in-memory truncation is applied).
func TruncateOutput(content string, workspaceRoot string) string {
	lines := strings.Split(content, "\n")
	totalLines := len(lines)
	totalBytes := len(content)

	if totalLines <= MaxLines && totalBytes <= MaxBytes {
		return content
	}

	result := &TruncationResult{
		Truncated: true,
		FullLines: totalLines,
		FullBytes: totalBytes,
	}

	// Step 1: Truncate by lines if needed.
	var preview string
	if totalLines > MaxLines {
		half := MaxLines / 2
		headLines := lines[:half]
		tailLines := lines[totalLines-half:]
		omitted := totalLines - MaxLines

		var sb strings.Builder
		for _, l := range headLines {
			sb.WriteString(l)
			sb.WriteByte('\n')
		}
		sb.WriteString(fmt.Sprintf("\n... %d lines truncated ...\n\n", omitted))
		for _, l := range tailLines {
			sb.WriteString(l)
			sb.WriteByte('\n')
		}
		preview = sb.String()
	} else {
		preview = content
	}

	// Step 2: Truncate by bytes if still too large.
	if len(preview) > MaxBytes {
		// Keep the head portion that fits within budget, leaving room for the hint.
		headBudget := MaxBytes - 200 // reserve 200 bytes for hint
		if headBudget > 0 && headBudget < len(preview) {
			// Find a clean line boundary near the budget.
			cutIdx := headBudget
			for cutIdx > 0 && preview[cutIdx-1] != '\n' {
				cutIdx--
			}
			if cutIdx == 0 {
				cutIdx = headBudget // no newline found, hard cut
			}
			bytesOmitted := len(preview) - cutIdx
			preview = preview[:cutIdx] + fmt.Sprintf("\n... %d additional bytes truncated ...\n", bytesOmitted)
		}
	}

	result.Preview = preview

	// Step 3: Save full content to disk.
	if workspaceRoot != "" {
		savedPath, err := saveTruncatedContent(content, workspaceRoot)
		if err == nil {
			result.FilePath = savedPath
		}
	}

	// Step 4: Build hint.
	hint := formatTruncationHint(result)
	return preview + "\n" + hint
}

// formatTruncationHint builds the hint message appended to truncated output.
func formatTruncationHint(r *TruncationResult) string {
	if !r.Truncated {
		return ""
	}

	var parts []string
	if r.FullLines > MaxLines {
		parts = append(parts, fmt.Sprintf("%d lines", r.FullLines))
	}
	if r.FullBytes > MaxBytes {
		parts = append(parts, fmt.Sprintf("%d bytes", r.FullBytes))
	}
	summary := strings.Join(parts, ", ")

	if r.FilePath != "" {
		return fmt.Sprintf(
			"[Output truncated (%s). Full content saved to: %s. Use file_read with offset/limit to view specific sections.]",
			summary, r.FilePath,
		)
	}
	return fmt.Sprintf(
		"[Output truncated (%s). Use file_read with offset/limit to view specific sections.]",
		summary,
	)
}

// saveTruncatedContent writes the full content to .byte-ai/truncation/<hash>.txt
// and returns the file path.
func saveTruncatedContent(content string, workspaceRoot string) (string, error) {
	dir := filepath.Join(workspaceRoot, TruncationSubDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create truncation directory: %w", err)
	}

	// Use first 16 chars of SHA-256 as filename prefix for uniqueness.
	hash := sha256.Sum256([]byte(content))
	name := hex.EncodeToString(hash[:])[:16] + ".txt"
	fullPath := filepath.Join(dir, name)

	if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
		return "", fmt.Errorf("failed to write truncated content: %w", err)
	}

	return fullPath, nil
}

// CleanOldTruncations removes truncation files older than MaxTruncationAge.
// This should be called periodically to prevent unbounded disk usage.
func CleanOldTruncations(workspaceRoot string) error {
	dir := filepath.Join(workspaceRoot, TruncationSubDir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	cutoff := time.Now().Add(-MaxTruncationAge)
	var cleaned int

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			path := filepath.Join(dir, entry.Name())
			if err := os.Remove(path); err == nil {
				cleaned++
			}
		}
	}

	return nil
}
