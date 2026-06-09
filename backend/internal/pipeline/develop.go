package pipeline

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/format"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/workspace"
)

func init() {
	RegisterStage("develop", func(deps StageDeps) Stage {
		return NewDevelopStage(deps.LLM, deps.WS, deps.Cfg)
	})
}

// DevelopStage materializes generated code into the workspace filesystem.
// It intentionally does not run build/test validation; executable checks belong
// to the dedicated test/review stages, where failures can be shown to the LLM
// or the user without blocking file write-back.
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
	return nil
}

// Process writes generated files to disk and formats them.
// In Agent mode (UseAgent=true), the ReAct Agent has already written files
// via tools, so we only format them. In Standard mode, we write the
// generated_files from the generate stage output.
func (s *DevelopStage) Process(ctx context.Context, input *StageInput) (*StageOutput, error) {
	log.Printf("[Develop] ====== develop stage start ======")

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	ws := input.Workspace
	if ws == nil {
		ws = s.ws
	}
	if ws == nil {
		return nil, fmt.Errorf("develop: workspace is nil")
	}

	var successFiles []string
	var failureFiles []string
	var errorMessages []string
	constraints := ExtractStringSlice(input.StageData, "constraints")

	usedAgent := stageUsedAgent(input)

	if usedAgent {
		// ── Agent mode: files already written by tools, only format ──
		agentWritten := filterPathsByConstraints(extractAgentWrittenFiles(input.StageData), constraints)
		if len(agentWritten) > 0 {
			log.Printf("[Develop] Agent mode: formatting %d tool-written files", len(agentWritten))
			for _, path := range agentWritten {
				absPath := getAbsPath(ws, path)
				format.File(absPath)
				if err := verifyWorkspaceFile(ws, path); err != nil {
					failureFiles = append(failureFiles, path)
					errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
					continue
				}
				successFiles = append(successFiles, path)
			}
		} else {
			// Fallback: if agent_written_files is empty, fall through to
			// extracting from generated_files (agent may have produced text output).
			log.Printf("[Develop] Agent mode: no agent_written_files, checking generated_files")
			generatedFiles := filterGeneratedFilesByConstraints(s.extractGeneratedFiles(input.StageData), constraints)
			for path, content := range generatedFiles {
				if strings.TrimSpace(content) == "" {
					continue
				}
				if err := ws.WriteFile(path, []byte(content)); err != nil {
					failureFiles = append(failureFiles, path)
					errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
					continue
				}
				if err := verifyWorkspaceFile(ws, path); err != nil {
					failureFiles = append(failureFiles, path)
					errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
					continue
				}
				successFiles = append(successFiles, path)
			}
			for _, path := range successFiles {
				format.File(getAbsPath(ws, path))
			}
		}
	} else {
		// ── Standard mode: write generated_files from generate stage ──
		generatedFiles := filterGeneratedFilesByConstraints(s.extractGeneratedFiles(input.StageData), constraints)
		if len(generatedFiles) == 0 {
			return nil, fmt.Errorf("develop: no generated files found in stage data")
		}

		log.Printf("[Develop] Standard mode: writing %d files", len(generatedFiles))

		for path, content := range generatedFiles {
			if strings.TrimSpace(content) == "" {
				failureFiles = append(failureFiles, path)
				errorMessages = append(errorMessages, fmt.Sprintf("%s: empty content", path))
				log.Printf("[Develop] skip empty file: %s", path)
				continue
			}

			if isDiffContent(content) {
				log.Printf("[Develop] applying diff: %s (%d bytes)", path, len(content))
				if err := s.applyDiff(ws, path, content); err != nil {
					log.Printf("[Develop] diff apply failed, falling back to full write: %s (%v)", path, err)
					if writeErr := ws.WriteFile(path, []byte(content)); writeErr != nil {
						failureFiles = append(failureFiles, path)
						errorMessages = append(errorMessages, fmt.Sprintf("%s: diff apply failed: %v, write fallback failed: %v", path, err, writeErr))
						continue
					}
				}
				if err := verifyWorkspaceFile(ws, path); err != nil {
					failureFiles = append(failureFiles, path)
					errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
					continue
				}
				successFiles = append(successFiles, path)
				continue
			}

			if err := ws.WriteFile(path, []byte(content)); err != nil {
				failureFiles = append(failureFiles, path)
				errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
				log.Printf("[Develop] write failed: %s (%v)", path, err)
				continue
			}
			if err := verifyWorkspaceFile(ws, path); err != nil {
				failureFiles = append(failureFiles, path)
				errorMessages = append(errorMessages, fmt.Sprintf("%s: %v", path, err))
				log.Printf("[Develop] write verification failed: %s (%v)", path, err)
				continue
			}
			successFiles = append(successFiles, path)
			log.Printf("[Develop] write succeeded: %s (%d bytes)", path, len(content))
		}

		// Format all successfully written files
		log.Printf("[Develop] formatting %d written files", len(successFiles))
		for _, path := range successFiles {
			format.File(getAbsPath(ws, path))
		}
	}

	result := fmt.Sprintf("已成功处理 %d 个文件", len(successFiles))
	if len(failureFiles) > 0 {
		result += fmt.Sprintf(" (%d failed)", len(failureFiles))
	}
	if usedAgent {
		result += " (Agent mode: formatted tool-written files)"
	}

	confidence := float32(1.0)
	totalFiles := len(successFiles) + len(failureFiles)
	if totalFiles > 0 && len(failureFiles) > 0 {
		confidence = float32(len(successFiles)) / float32(totalFiles)
	}

	data := map[string]interface{}{
		"success_files": successFiles,
		"failure_files": failureFiles,
		"errors":        errorMessages,
		"constraints":   constraints,
	}

	log.Printf("[Develop] ====== develop stage complete: success=%d failed=%d ======", len(successFiles), len(failureFiles))

	return &StageOutput{
		Result:              result,
		Data:                data,
		Confidence:          confidence,
		RequiresHumanReview: len(failureFiles) > 0 || len(successFiles) == 0,
		FilesModified:       successFiles,
	}, nil
}

func stageUsedAgent(input *StageInput) bool {
	if input == nil {
		return false
	}
	if input.StageData != nil {
		if used, ok := input.StageData["used_agent"].(bool); ok {
			return used
		}
		if mode, ok := input.StageData["generation_mode"].(string); ok {
			return strings.EqualFold(mode, "agent")
		}
	}
	return input.UseAgent
}

func verifyWorkspaceFile(ws *workspace.Workspace, path string) error {
	if ws == nil {
		return fmt.Errorf("workspace is nil")
	}
	if _, err := ws.ReadFile(path); err != nil {
		return fmt.Errorf("write verification failed: %w", err)
	}
	return nil
}

// extractAgentWrittenFiles returns the list of files written by the Agent's
// tools during the generate stage. These are stored in StageData by
// processWithAgent.
func extractAgentWrittenFiles(data map[string]interface{}) []string {
	if data == nil {
		return nil
	}
	raw, ok := data["agent_written_files"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	default:
		return nil
	}
}

// extractGeneratedFiles pulls the generated_files map from stage data.
func (s *DevelopStage) extractGeneratedFiles(data map[string]interface{}) map[string]string {
	return s.extractGeneratedFilesFromKey(data, "generated_files")
}

// extractGeneratedFilesFromKey pulls a file map from stage data by key name.
func (s *DevelopStage) extractGeneratedFilesFromKey(data map[string]interface{}, key string) map[string]string {
	if data == nil {
		return nil
	}
	raw, ok := data[key]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case map[string]string:
		return sanitizeGeneratedFileMap(v)
	case map[string]interface{}:
		result := make(map[string]string, len(v))
		for k, val := range v {
			if str, ok := val.(string); ok {
				result[k] = str
			}
		}
		return sanitizeGeneratedFileMap(result)
	default:
		return nil
	}
}

func sanitizeGeneratedFileMap(files map[string]string) map[string]string {
	if len(files) == 0 {
		return files
	}
	result := make(map[string]string, len(files))
	for path, content := range files {
		cleanPath, ok := normalizeGeneratedPath(path)
		if !ok {
			continue
		}
		result[cleanPath] = content
	}
	return result
}

func isDiffContent(content string) bool {
	return strings.Contains(content, "--- ") && strings.Contains(content, "+++ ") && strings.Contains(content, "@@ ")
}

func (s *DevelopStage) applyDiff(ws *workspace.Workspace, path string, diffContent string) error {
	result, err := ws.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot read original file for diff: %w", err)
	}

	patched, err := applySimplePatch(result.Content, diffContent)
	if err != nil {
		return err
	}

	return ws.WriteFile(path, []byte(patched))
}

func applySimplePatch(original, diff string) (string, error) {
	lines := strings.Split(original, "\n")
	diffLines := strings.Split(diff, "\n")

	type hunk struct {
		oldStart int
		changes  []string
	}

	var hunks []hunk
	var current *hunk

	for _, dl := range diffLines {
		if strings.HasPrefix(dl, "@@ ") {
			if current != nil {
				hunks = append(hunks, *current)
			}
			var oldStart, oldCount, newStart, newCount int
			if _, err := fmt.Sscanf(dl, "@@ -%d,%d +%d,%d @@", &oldStart, &oldCount, &newStart, &newCount); err != nil {
				if _, err := fmt.Sscanf(dl, "@@ -%d +%d @@", &oldStart, &newStart); err != nil {
					return original, fmt.Errorf("invalid hunk header: %s", dl)
				}
			}
			current = &hunk{oldStart: oldStart}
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

	for i := len(hunks) - 1; i >= 0; i-- {
		h := hunks[i]
		var newLines []string
		oldCount := 0

		for _, change := range h.changes {
			switch {
			case strings.HasPrefix(change, "+"):
				newLines = append(newLines, strings.TrimPrefix(change, "+"))
			case strings.HasPrefix(change, " "):
				newLines = append(newLines, strings.TrimPrefix(change, " "))
				oldCount++
			case strings.HasPrefix(change, "-"):
				oldCount++
			}
		}

		start := h.oldStart - 1
		if start < 0 {
			start = 0
		}
		end := start + oldCount
		if end > len(lines) {
			end = len(lines)
		}

		replacement := make([]string, 0, len(lines)-oldCount+len(newLines))
		replacement = append(replacement, lines[:start]...)
		replacement = append(replacement, newLines...)
		replacement = append(replacement, lines[end:]...)
		lines = replacement
	}

	return strings.Join(lines, "\n"), nil
}

func getAbsPath(ws *workspace.Workspace, relPath string) string {
	if ws == nil {
		return relPath
	}
	return filepath.Join(ws.RootPath(), filepath.Clean(relPath))
}
