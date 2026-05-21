package pipeline

import (
	"fmt"
	"regexp"
	"strings"
)

// DiffHunk represents a single hunk from a unified diff.
type DiffHunk struct {
	FileName string
	OldStart int
	NewStart int
	Lines    []DiffLine
}

// DiffLine represents a single line within a diff hunk.
type DiffLine struct {
	Kind    DiffLineKind // add, remove, or context
	Content string
}

// DiffLineKind classifies a line in a diff hunk.
type DiffLineKind int

const (
	DiffContext DiffLineKind = iota
	DiffAdd
	DiffRemove
)

var (
	// Matches unified diff hunk header: @@ -oldStart[,oldCount] +newStart[,newCount] @@
	hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

	// Matches the --- a/path or +++ b/path lines in unified diff
	oldFileRe = regexp.MustCompile(`^--- (?:a/)?(.+)$`)
	newFileRe = regexp.MustCompile(`^\+\+\+ (?:b/)?(.+)$`)

	// Matches diff --git a/path b/path headers
	gitHeaderRe = regexp.MustCompile(`^diff --git a/.+ b/(.+)$`)
)

// ParseUnifiedDiff parses a unified diff text into structured hunks.
// It supports both standard unified diff and git diff output formats.
func ParseUnifiedDiff(diffText string) []DiffHunk {
	var hunks []DiffHunk
	var current *DiffHunk
	currentFile := ""

	lines := strings.Split(diffText, "\n")

	for _, line := range lines {
		// Try to extract file name from diff --git header
		if m := gitHeaderRe.FindStringSubmatch(line); len(m) >= 2 {
			currentFile = m[1]
			continue
		}

		// Try to extract file name from --- / +++ lines
		if m := oldFileRe.FindStringSubmatch(line); len(m) >= 2 {
			if currentFile == "" {
				currentFile = m[1]
			}
			continue
		}
		if m := newFileRe.FindStringSubmatch(line); len(m) >= 2 {
			if currentFile == "" {
				currentFile = m[1]
			}
			continue
		}

		// Try to match hunk header
		if m := hunkHeaderRe.FindStringSubmatch(line); len(m) >= 3 {
			if current != nil {
				hunks = append(hunks, *current)
			}

			oldStart := mustAtoi(m[1])
			newStart := mustAtoi(m[2])

			current = &DiffHunk{
				FileName: currentFile,
				OldStart: oldStart,
				NewStart: newStart,
			}
			continue
		}

		// If we are inside a hunk, classify the line
		if current != nil {
			if strings.HasPrefix(line, "+") {
				current.Lines = append(current.Lines, DiffLine{
					Kind:    DiffAdd,
					Content: strings.TrimPrefix(line, "+"),
				})
			} else if strings.HasPrefix(line, "-") {
				current.Lines = append(current.Lines, DiffLine{
					Kind:    DiffRemove,
					Content: strings.TrimPrefix(line, "-"),
				})
			} else {
				content := line
				if strings.HasPrefix(line, " ") {
					content = strings.TrimPrefix(line, " ")
				}
				current.Lines = append(current.Lines, DiffLine{
					Kind:    DiffContext,
					Content: content,
				})
			}
		}
	}

	if current != nil {
		hunks = append(hunks, *current)
	}

	return hunks
}

// ApplyDiff applies the given hunks to originalContent and returns the
// resulting string. It works by building the new content from the diff
// instructions: context lines are kept from the original, removed lines
// are skipped, and added lines are inserted.
func ApplyDiff(originalContent string, hunks []DiffHunk) (string, error) {
	if len(hunks) == 0 {
		return originalContent, nil
	}

	origLines := strings.Split(originalContent, "\n")
	var result []string
	origIdx := 0

	for hi, hunk := range hunks {
		// Copy unchanged lines before this hunk
		targetLine := hunk.OldStart - 1 // convert to 0-based
		if targetLine < 0 {
			targetLine = 0
		}
		for origIdx < targetLine && origIdx < len(origLines) {
			result = append(result, origLines[origIdx])
			origIdx++
		}

		// Process hunk lines
		for _, dl := range hunk.Lines {
			switch dl.Kind {
			case DiffContext:
				if origIdx < len(origLines) {
					result = append(result, origLines[origIdx])
					origIdx++
				} else {
					result = append(result, dl.Content)
				}
			case DiffRemove:
				// Skip the removed line from the original
				if origIdx < len(origLines) {
					origIdx++
				}
			case DiffAdd:
				result = append(result, dl.Content)
			}
		}

		// If this is the last hunk, append remaining original lines
		if hi == len(hunks)-1 {
			for origIdx < len(origLines) {
				result = append(result, origLines[origIdx])
				origIdx++
			}
		}
	}

	return strings.Join(result, "\n"), nil
}

// ExtractFilePaths pulls file paths out of a unified diff text. It
// looks at diff --git, ---, and +++ header lines to collect unique
// paths in order of first appearance.
func ExtractFilePaths(diffText string) []string {
	seen := make(map[string]bool)
	var paths []string

	lines := strings.Split(diffText, "\n")
	for _, line := range lines {
		if m := gitHeaderRe.FindStringSubmatch(line); len(m) >= 2 {
			p := m[1]
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
			continue
		}
		if m := newFileRe.FindStringSubmatch(line); len(m) >= 2 {
			p := m[1]
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}

	return paths
}

// mustAtoi converts a string to int. Returns 0 on failure (which is safe
// for diff line numbers since they start at 1).
func mustAtoi(s string) int {
	var n int
	fmt.Sscanf(s, "%d", &n)
	return n
}
