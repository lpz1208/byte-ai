package pipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

// DevelopStage materializes generated code into the workspace filesystem.
// It supports both full-file writes and diff application.
type DevelopStage struct {
	llm *llm.Client
	ws  *workspace.Workspace
	cfg *config.Config
}

// NewDevelopStage constructs a DevelopStage.
func NewDevelopStage(c *llm.Client, ws *workspace.Workspace, cfg *config.Config) *DevelopStage {
	return &DevelopStage{llm: c, ws: ws, cfg: cfg}
}

func (s *DevelopStage) Name() string    { return "develop" }
func (s *DevelopStage) Type() StageType { return StageTypeDevelop }
func (s *DevelopStage) HumanIntervention() *InterventionPoint {
	return nil // develop is automatic
}

// Process executes the develop stage, writing generated files to disk.
func (s *DevelopStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Use the pipeline-specific workspace (sandbox) when available,
	// falling back to the global workspace.
	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	if ws == nil {
		return nil, fmt.Errorf("develop: workspace is nil")
	}

	// Extract generated files from the generate stage
	generatedFiles := s.extractGeneratedFiles(input.StageData)
	if len(generatedFiles) == 0 {
		return nil, fmt.Errorf("develop: no generated files found in stage data")
	}

	var successFiles []string
	var failureFiles []string
	var errorMessages []string

	// Process each file
	for path, content := range generatedFiles {
		if strings.TrimSpace(content) == "" {
			failureFiles = append(failureFiles, path)
			errorMessages = append(errorMessages, fmt.Sprintf("%s: empty content", path))
			continue
		}

		// Check if this is a diff
		if isDiffContent(content) {
			err := s.applyDiff(ws, path, content)
			if err != nil {
				// Fall back to full file write
				if writeErr := ws.WriteFile(path, []byte(content)); writeErr != nil {
					failureFiles = append(failureFiles, path)
					errorMessages = append(errorMessages, fmt.Sprintf("%s: diff apply failed: %v, write fallback failed: %v", path, err, writeErr))
					continue
				}
			}
			successFiles = append(successFiles, path)
		} else {
			// Full file write
			if err := ws.WriteFile(path, []byte(content)); err != nil {
				failureFiles = append(failureFiles, path)
				errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
				continue
			}
			successFiles = append(successFiles, path)
		}
	}

	// Build result
	result := fmt.Sprintf("Written %d/%d files successfully", len(successFiles), len(generatedFiles))
	if len(failureFiles) > 0 {
		result += fmt.Sprintf(" (%d failed)", len(failureFiles))
	}

	confidence := float32(1.0)
	if len(failureFiles) > 0 {
		confidence = float32(len(successFiles)) / float32(len(generatedFiles))
	}

	data := map[string]interface{}{
		"success_files": successFiles,
		"failure_files": failureFiles,
		"errors":        errorMessages,
	}

	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: false,
		FilesModified:       successFiles,
	}, nil
}

// extractGeneratedFiles pulls the generated_files map from stage data.
func (s *DevelopStage) extractGeneratedFiles(data map[string]interface{}) map[string]string {
	if data == nil {
		return nil
	}
	raw, ok := data["generated_files"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case map[string]string:
		return v
	case map[string]interface{}:
		result := make(map[string]string, len(v))
		for k, val := range v {
			if s, ok := val.(string); ok {
				result[k] = s
			}
		}
		return result
	default:
		return nil
	}
}

// isDiffContent checks if the content looks like a unified diff.
func isDiffContent(content string) bool {
	return strings.Contains(content, "--- ") && strings.Contains(content, "+++ ") && strings.Contains(content, "@@ ")
}

// applyDiff applies a unified diff to an existing file in the workspace.
func (s *DevelopStage) applyDiff(ws *workspace.Workspace, path string, diffContent string) error {
	// Read original content
	result, err := ws.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot read original file for diff: %w", err)
	}

	original := result.Content
	patched, err := applySimplePatch(original, diffContent)
	if err != nil {
		return err
	}

	return ws.WriteFile(path, []byte(patched))
}

// applySimplePatch applies a basic unified diff. This handles the common
// case of additions and replacements. For production use, consider a
// proper diff library.
func applySimplePatch(original, diff string) (string, error) {
	lines := strings.Split(original, "\n")
	diffLines := strings.Split(diff, "\n")

	// Parse hunks
	type hunk struct {
		oldStart, oldCount int
		newStart, newCount int
		changes            []string
	}

	var hunks []hunk
	var current *hunk

	for _, dl := range diffLines {
		if strings.HasPrefix(dl, "@@ ") {
			if current != nil {
				hunks = append(hunks, *current)
			}
			// Parse @@ -oldStart,oldCount +newStart,newCount @@
			var os, oc, ns, nc int
			fmt.Sscanf(dl, "@@ -%d,%d +%d,%d @@", &os, &oc, &ns, &nc)
			current = &hunk{oldStart: os, oldCount: oc, newStart: ns, newCount: nc}
			continue
		}
		if current != nil && (strings.HasPrefix(dl, "+") || strings.HasPrefix(dl, "-") || strings.HasPrefix(dl, " ")) {
			current.changes = append(current.changes, dl)
		}
	}
	if current != nil {
		hunks = append(hunks, *current)
	}

	if len(hunks) == 0 {
		return original, fmt.Errorf("no hunks found in diff")
	}

	// Apply hunks in reverse order to preserve line numbers
	for i := len(hunks) - 1; i >= 0; i-- {
		h := hunks[i]

		// Collect new lines from the diff changes
		var newLines []string
		for _, change := range h.changes {
			if strings.HasPrefix(change, "+") {
				newLines = append(newLines, strings.TrimPrefix(change, "+"))
			} else if strings.HasPrefix(change, " ") {
				newLines = append(newLines, strings.TrimPrefix(change, " "))
			}
			// Lines starting with "-" are removed (not added to newLines)
		}

		// Calculate how many old lines to replace
		oldCount := 0
		for _, change := range h.changes {
			if !strings.HasPrefix(change, "+") {
				oldCount++
			}
		}

		// Replace in the lines array
		h.oldStart-- // adjust for 0-indexing
		if h.oldStart < 0 {
			h.oldStart = 0
		}

		end := h.oldStart + oldCount
		if end > len(lines) {
			end = len(lines)
		}

		replacement := make([]string, len(lines[:h.oldStart]))
		copy(replacement, lines[:h.oldStart])
		replacement = append(replacement, newLines...)
		replacement = append(replacement, lines[end:]...)
		lines = replacement
	}

	return strings.Join(lines, "\n"), nil
}
