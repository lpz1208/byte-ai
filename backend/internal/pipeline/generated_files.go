package pipeline

import (
	"bufio"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	fileEnvelopeRE = regexp.MustCompile(`(?s)<<<FILE:\s*([^>\r\n]+?)>>>\s*\r?\n?(.*?)(?:<<<ENDFILE(?::[^>\r\n]*)?(?:>>>)?)`)
	// The <<<ENDFILE terminator is REQUIRED, not optional. With an optional
	// terminator the non-greedy content collapses to "" and any markdown list
	// item ("- file.ext description") in prose would be parsed as an empty file,
	// polluting generated_files and tripping the develop fix-loop. The loose form
	// by definition still carries the end marker, so requiring it is correct.
	looseFileRE  = regexp.MustCompile(`(?ms)(?:^|\n)[ \t]*-\s*([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+)[ \t]+(.*?)<<<ENDFILE(?::[^>\r\n]*)?(?:>>>)?`)
	fencedFileRE = regexp.MustCompile("(?m)^```([\\w./_-]+\\.[\\w]+)\\s*\\n((?:.*\\n)*?)```")
)

// parseGeneratedFileBlocks extracts model-produced complete-file outputs.
// It accepts the canonical envelope as well as the common malformed form:
//
//	-path/to/file.ext file contents... <<<ENDFILE
//
// The loose form exists because some models drop the <<<FILE: ...>>> header
// while preserving the end marker. Paths are sanitized before returning so
// downstream stages never treat content as part of a filename.
func parseGeneratedFileBlocks(text string) map[string]string {
	result := make(map[string]string)
	envelopeMatches := fileEnvelopeRE.FindAllStringSubmatch(text, -1)
	looseMatches := looseFileRE.FindAllStringSubmatch(text, -1)
	addMatches(result, envelopeMatches)
	addMatches(result, looseMatches)
	addLinePathBlocks(result, maskGeneratedBlockMatches(text, envelopeMatches, looseMatches))
	return result
}

func maskGeneratedBlockMatches(text string, matchSets ...[][]string) string {
	for _, matches := range matchSets {
		for _, m := range matches {
			if len(m) == 0 || m[0] == "" {
				continue
			}
			text = strings.Replace(text, m[0], strings.Repeat("\n", strings.Count(m[0], "\n")), 1)
		}
	}
	return fencedFileRE.ReplaceAllStringFunc(text, func(match string) string {
		return strings.Repeat("\n", strings.Count(match, "\n"))
	})
}

func addLinePathBlocks(result map[string]string, text string) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 1024), 1024*1024)

	var currentPath string
	var content []string
	inBlock := false

	flush := func() {
		if currentPath != "" {
			result[currentPath] = strings.TrimSuffix(strings.Join(content, "\n"), "\n")
		}
		currentPath = ""
		content = nil
		inBlock = false
	}

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "<<<ENDFILE") {
			if inBlock {
				flush()
			}
			continue
		}

		if !inBlock {
			if path, ok := normalizeGeneratedPath(trimmed); ok {
				currentPath = path
				content = content[:0]
				inBlock = true
			}
			continue
		}

		// If a model forgot an ENDFILE marker before starting another obvious
		// path line, abandon the incomplete block instead of merging files.
		if path, ok := normalizeGeneratedPath(trimmed); ok && len(content) == 0 {
			currentPath = path
			content = content[:0]
			continue
		}
		content = append(content, line)
	}
}

func parseFencedFileBlocks(text string) map[string]string {
	result := make(map[string]string)
	matches := fencedFileRE.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		path, ok := normalizeGeneratedPath(m[1])
		if !ok || isLanguageID(path) {
			continue
		}
		result[path] = strings.TrimSuffix(m[2], "\n")
	}
	return result
}

func addMatches(result map[string]string, matches [][]string) {
	for _, m := range matches {
		if len(m) < 3 {
			continue
		}
		path, ok := normalizeGeneratedPath(m[1])
		if !ok {
			continue
		}
		content := strings.TrimPrefix(m[2], "\n")
		content = strings.TrimSuffix(content, "\n")
		result[path] = content
	}
}

func normalizeGeneratedPath(raw string) (string, bool) {
	path := strings.TrimSpace(raw)
	// Trim surrounding quotes, brackets, and punctuation that LLMs often wrap
	// around file paths. '.' is intentionally NOT in the cutset: a leading dot
	// is a legitimate part of real paths (dotfiles like .gitignore/.env and
	// dot-directories like .super-individual/). Stripping it corrupted such
	// paths — e.g. the knowledge stage's ".super-individual/knowledge-*.md"
	// became "super-individual/...", which then failed to sync and aborted the
	// pipeline. "./" and "../" prefixes are still normalized by filepath.Clean
	// below, and traversal/absolute paths are rejected by the checks that follow.
	path = strings.Trim(path, "'\"` ,;:()[]{}<>")
	path = strings.ReplaceAll(path, "\\", "/")

	if path == "" ||
		strings.ContainsAny(path, "\r\n\t ") ||
		strings.Contains(path, "<<<") ||
		strings.Contains(path, ">>>") {
		return "", false
	}

	clean := filepath.ToSlash(filepath.Clean(path))
	if clean == "." ||
		clean == "/" ||
		clean == ".." ||
		strings.HasPrefix(clean, "../") ||
		strings.HasPrefix(clean, "/") ||
		strings.Contains(clean, ":") {
		return "", false
	}

	base := filepath.Base(clean)
	if !strings.Contains(base, ".") {
		return "", false
	}

	return clean, true
}

// NormalizeGeneratedPath exposes the same generated-file path validation to
// orchestrator sync code, where FilesModified can come from older stage data.
func NormalizeGeneratedPath(raw string) (string, bool) {
	return normalizeGeneratedPath(raw)
}
