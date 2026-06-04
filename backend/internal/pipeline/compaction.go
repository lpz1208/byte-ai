package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
)

// ---------------------------------------------------------------------------
// Token estimation
// ---------------------------------------------------------------------------

// EstimateTokens returns a rough token count for the given text.
// Uses the 4-chars-per-token heuristic consistent with the LLM client.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	return len(text) / 4
}

// EstimateStageDataTokens computes a total token estimate for all values in
// the stage data map by serialising each value to JSON and summing lengths.
func EstimateStageDataTokens(data map[string]interface{}) int {
	if data == nil {
		return 0
	}
	total := 0
	for k, v := range data {
		total += EstimateTokens(k)
		switch val := v.(type) {
		case string:
			total += EstimateTokens(val)
		default:
			if b, err := json.Marshal(v); err == nil {
				total += EstimateTokens(string(b))
			}
		}
	}
	return total
}

// ---------------------------------------------------------------------------
// Overflow detection
// ---------------------------------------------------------------------------

// UsableTokens calculates how many tokens are actually available for context.
// usable = contextWindow - buffer
func UsableTokens(contextWindow, buffer int) int {
	usable := contextWindow - buffer
	if usable < 0 {
		return 0
	}
	return usable
}

// IsOverflow returns true when the accumulated token count exceeds the usable
// context window.
func IsOverflow(totalTokens, contextWindow int, cfg *config.Config) int {
	if !cfg.Context.Compaction.Enabled || !cfg.Context.Compaction.Auto {
		return 0
	}
	usable := UsableTokens(contextWindow, cfg.Context.Compaction.Buffer)
	if totalTokens >= usable {
		return totalTokens
	}
	return 0
}

// ---------------------------------------------------------------------------
// Head / Tail selection
// ---------------------------------------------------------------------------

// Select splits completed stage names into head (to be summarised) and tail
// (preserved verbatim).  tail = the most recent tailStages completed stages;
// head = everything before that.  stageOrder must list stages in pipeline
// execution order; only stages present in stageOutputs are considered.
func Select(stageOutputs map[string]*StageOutput, stageOrder []string, tailStages int) (head []string, tail []string) {
	// Filter to completed stages only, preserving order.
	completed := make([]string, 0, len(stageOrder))
	for _, name := range stageOrder {
		if _, ok := stageOutputs[name]; ok {
			completed = append(completed, name)
		}
	}

	if len(completed) == 0 {
		return nil, nil
	}

	if tailStages <= 0 || tailStages >= len(completed) {
		// Compress everything, keep nothing.
		return completed, nil
	}

	split := len(completed) - tailStages
	return completed[:split], completed[split:]
}

// ---------------------------------------------------------------------------
// Compaction summary template
// ---------------------------------------------------------------------------

const compactionSummaryTemplate = `Output exactly the Markdown structure shown inside <template> and keep the section order unchanged. Do not include the <template> tags in your response.
<template>
## Goal
- [single-sentence task summary]

## Progress
- [stage name: COMPLETED/IN-PROGRESS, key output, one per line]

## Key Decisions
- [decision and rationale, one per line]

## Constraints
- [technical constraints, language/framework requirements, or "(none)"]

## Critical Context
- [important technical facts, errors encountered, open questions, or "(none)"]

## Next Steps
- [what the next stages should focus on, or "(none)"]

## Relevant Files
- [file or directory path: why it matters, or "(none)"]
</template>`

// ---------------------------------------------------------------------------
// LLM-driven summarisation
// ---------------------------------------------------------------------------

// CompactStages uses the LLM to generate a structured summary of the given
// head stages' output data.  If previousSummary is non-empty it is passed as
// an anchored summary for incremental updating.
func CompactStages(ctx context.Context, llmClient *llm.Client, stageOutputs map[string]*StageOutput, headStages []string, previousSummary string) (string, error) {
	// 1. Collect context text from head stages.
	var contexts []string
	for _, name := range headStages {
		out := stageOutputs[name]
		if out == nil {
			continue
		}
		contexts = append(contexts, formatStageData(name, out))
	}

	if len(contexts) == 0 {
		return "", fmt.Errorf("no stage data to compact")
	}

	// 2. Build prompt.
	systemPrompt, userPrompt := buildCompactionPrompt(contexts, previousSummary)

	// 3. Call LLM.
	log.Printf("[Compaction] Calling LLM for compaction summary (head_stages=%d, previous_summary=%d chars)",
		len(headStages), len(previousSummary))

	resp, _, err := llmClient.Chat(userPrompt, systemPrompt)
	if err != nil {
		return "", fmt.Errorf("compaction LLM call failed: %w", err)
	}

	log.Printf("[Compaction] Summary generated: %d chars", len(resp))
	return resp, nil
}

// formatStageData serialises a single stage's output into human-readable text.
func formatStageData(stageName string, output *StageOutput) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("### Stage: %s\n", stageName))
	sb.WriteString(fmt.Sprintf("**Result**: %s\n", output.Result))

	if output.Data != nil {
		// Already compacted — just forward the summary.
		if compacted, _ := output.Data["_compacted"].(bool); compacted {
			if summary, ok := output.Data["_compaction_summary"].(string); ok {
				sb.WriteString("\n**Previous Summary**:\n")
				sb.WriteString(summary)
				sb.WriteString("\n")
				return sb.String()
			}
		}

		sb.WriteString("\n**Data**:\n")
		// Pretty-print key fields.
		keys := make([]string, 0, len(output.Data))
		for k := range output.Data {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := output.Data[k]
			switch val := v.(type) {
			case string:
				sb.WriteString(fmt.Sprintf("- %s: %s\n", k, val))
			default:
				if b, err := json.Marshal(v); err == nil {
					text := string(b)
					if len(text) > 500 {
						text = text[:497] + "..."
					}
					sb.WriteString(fmt.Sprintf("- %s: %s\n", k, text))
				}
			}
		}
	}

	if len(output.FilesModified) > 0 {
		sb.WriteString(fmt.Sprintf("\n**Files Modified**: %s\n", strings.Join(output.FilesModified, ", ")))
	}

	return sb.String()
}

// buildCompactionPrompt constructs system + user prompts for the compaction LLM call.
func buildCompactionPrompt(contexts []string, previousSummary string) (string, string) {
	systemPrompt := `You are a context compression assistant. Your job is to produce a concise but complete summary of the pipeline stage outputs provided below. Preserve all critical technical details, decisions, file paths, and facts that downstream stages will need. Remove redundancy but never drop actionable information.

` + compactionSummaryTemplate

	var userPrompt strings.Builder

	if previousSummary != "" {
		userPrompt.WriteString("Update the anchored summary below using the new pipeline stage data above.\n")
		userPrompt.WriteString("Preserve still-true details, remove stale details, and merge in the new facts.\n\n")
		userPrompt.WriteString("<previous-summary>\n")
		userPrompt.WriteString(previousSummary)
		userPrompt.WriteString("\n</previous-summary>\n\n")
	} else {
		userPrompt.WriteString("Create a new anchored summary from the pipeline stage data below.\n\n")
	}

	userPrompt.WriteString("--- Pipeline Stage Data ---\n\n")
	for _, c := range contexts {
		userPrompt.WriteString(c)
		userPrompt.WriteString("\n\n")
	}

	return systemPrompt, userPrompt.String()
}

// ---------------------------------------------------------------------------
// Tool output pruning
// ---------------------------------------------------------------------------

// prunableKeys identifies data keys that likely contain large tool output
// and are safe to prune without losing critical decision-making context.
var prunableKeys = map[string]bool{
	"raw_output":        true,
	"test_result":       true,
	"build_result":      true,
	"project_context":   true,
	"file_tree":         true,
	"key_files_content": true,
	"workspace_context": true,
	"style_dna":         true,
}

// PruneToolOutputs scans stage data maps and replaces large tool output strings
// with a pruned placeholder, protecting the most recent protectTokens worth of
// content. Stages are walked from oldest to newest; pruning stops once the
// accumulated (protected) token count reaches protectTokens.
func PruneToolOutputs(stageOutputs map[string]*StageOutput, stageOrder []string, protectTokens int) {
	if protectTokens <= 0 {
		protectTokens = 40000
	}

	// Walk stages from newest to oldest, accumulating protected token count.
	protected := 0
	pruned := 0

	for i := len(stageOrder) - 1; i >= 0; i-- {
		name := stageOrder[i]
		out, ok := stageOutputs[name]
		if !ok || out == nil || out.Data == nil {
			continue
		}

		// Skip already compacted stages.
		if compacted, _ := out.Data["_compacted"].(bool); compacted {
			continue
		}

		// Calculate tokens in this stage's data.
		stageTokens := 0
		for k, v := range out.Data {
			if !prunableKeys[k] {
				continue
			}
			switch val := v.(type) {
			case string:
				stageTokens += EstimateTokens(val)
			default:
				if b, err := json.Marshal(v); err == nil {
					stageTokens += EstimateTokens(string(b))
				}
			}
		}

		// If we haven't filled the protect budget yet, protect this stage.
		if protected+stageTokens <= protectTokens {
			protected += stageTokens
			continue
		}

		// We've exceeded the protect budget — prune this stage's large outputs.
		for k, v := range out.Data {
			if !prunableKeys[k] {
				continue
			}
			var sizeStr string
			switch val := v.(type) {
			case string:
				sizeStr = fmt.Sprintf("%d bytes", len(val))
			default:
				if b, err := json.Marshal(v); err == nil {
					sizeStr = fmt.Sprintf("%d bytes", len(b))
				} else {
					sizeStr = "large"
				}
			}
			out.Data[k] = fmt.Sprintf("[pruned, %s]", sizeStr)
			pruned++
		}
	}

	if pruned > 0 {
		log.Printf("[Compaction] Pruned %d large tool outputs from old stages (protected %d tokens in recent stages)", pruned, protected)
	}
}

// ---------------------------------------------------------------------------
// Token-budget-based tail selection
// ---------------------------------------------------------------------------

// PreserveRecentTokens calculates the token budget for the tail (preserved)
// section. Returns min(8000, max(2000, usable*0.25)) where
// usable = contextWindow - buffer. An override > 0 takes precedence.
func PreserveRecentTokens(contextWindow, buffer, override int) int {
	if override > 0 {
		return override
	}
	usable := contextWindow - buffer
	if usable <= 0 {
		return 2000
	}
	calculated := usable / 4 // 25% of usable
	if calculated < 2000 {
		return 2000
	}
	if calculated > 8000 {
		return 8000
	}
	return calculated
}

// SelectByTokenBudget splits completed stages into head/tail based on a token
// budget for the tail. It walks from the newest completed stage backward,
// accumulating tokens, and includes stages until the budget is exhausted.
// This is more adaptive than the fixed-count Select() function.
func SelectByTokenBudget(stageOutputs map[string]*StageOutput, stageOrder []string, preserveTokens int) (head []string, tail []string) {
	// Filter to completed stages only, preserving order.
	completed := make([]string, 0, len(stageOrder))
	for _, name := range stageOrder {
		if _, ok := stageOutputs[name]; ok {
			completed = append(completed, name)
		}
	}

	if len(completed) == 0 {
		return nil, nil
	}

	if preserveTokens <= 0 {
		// No budget — compress everything.
		return completed, nil
	}

	// Walk backward from newest, accumulating tokens.
	used := 0
	splitIdx := len(completed) // default: all head, no tail
	for i := len(completed) - 1; i >= 0; i-- {
		name := completed[i]
		out := stageOutputs[name]
		if out == nil {
			continue
		}
		tokens := EstimateStageDataTokens(out.Data)
		if used+tokens > preserveTokens {
			break
		}
		used += tokens
		splitIdx = i
	}

	if splitIdx >= len(completed) {
		return completed, nil
	}

	return completed[:splitIdx], completed[splitIdx:]
}
