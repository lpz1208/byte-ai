package pipeline

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/super-individual/backend/internal/workspace"
)

// ReportSummary describes a generated run report.
type ReportSummary struct {
	PipelineID string `json:"pipeline_id"`
	Path       string `json:"path"`
	Summary    string `json:"summary"`
}

// WriteRunReport writes an auditable report into the pipeline workspace.
func WriteRunReport(ws *workspace.Workspace, state *PipelineState, metrics *MetricsRecord) (*ReportSummary, error) {
	if ws == nil {
		return nil, fmt.Errorf("report: workspace is nil")
	}
	if state == nil {
		return nil, fmt.Errorf("report: pipeline state is nil")
	}
	dir := fmt.Sprintf(".super-individual/runs/%s", state.ID)
	if err := ws.MkdirAll(dir); err != nil {
		return nil, err
	}
	path := dir + "/run-report.md"
	content := BuildRunReport(state, metrics)
	if err := ws.WriteFile(path, []byte(content)); err != nil {
		return nil, err
	}
	return &ReportSummary{
		PipelineID: state.ID,
		Path:       path,
		Summary:    fmt.Sprintf("Run report generated for %s (%s)", state.ID, state.Status),
	}, nil
}

func BuildRunReport(state *PipelineState, metrics *MetricsRecord) string {
	var sb strings.Builder
	sb.WriteString("# Super Individual Run Report\n\n")
	sb.WriteString(fmt.Sprintf("- Pipeline ID: `%s`\n", state.ID))
	sb.WriteString(fmt.Sprintf("- Status: `%s`\n", state.Status))
	sb.WriteString(fmt.Sprintf("- Current Stage: `%s`\n", state.CurrentStage))
	sb.WriteString(fmt.Sprintf("- Created At: %s\n", state.CreatedAt.Format(time.RFC3339)))
	sb.WriteString(fmt.Sprintf("- Updated At: %s\n", state.UpdatedAt.Format(time.RFC3339)))
	if state.Error != "" {
		sb.WriteString(fmt.Sprintf("- Error: %s\n", state.Error))
	}
	sb.WriteString("\n## Original Requirement\n\n")
	sb.WriteString(state.Input)
	sb.WriteString("\n\n")

	if len(state.ReplayEvents) > 0 {
		sb.WriteString("## Replay Events\n\n")
		for _, ev := range state.ReplayEvents {
			sb.WriteString(fmt.Sprintf("- %s: replay from `%s`; cleared: %s; input: %s\n",
				ev.CreatedAt.Format(time.RFC3339), ev.Stage, strings.Join(ev.ClearedStages, ", "), ev.Input))
		}
		sb.WriteString("\n")
	}

	stageNames := sortedStageOutputNames(state.StageOutputs)
	sb.WriteString("## Stage Summaries\n\n")
	for _, name := range stageNames {
		out := state.StageOutputs[name]
		if out == nil {
			continue
		}
		sb.WriteString(fmt.Sprintf("### %s\n\n", name))
		sb.WriteString(fmt.Sprintf("- Result: %s\n", out.Result))
		sb.WriteString(fmt.Sprintf("- Confidence: %.2f\n", out.Confidence))
		if out.RequiresHumanReview {
			sb.WriteString("- Human Review: required\n")
		}
		if len(out.FilesModified) > 0 {
			sb.WriteString(fmt.Sprintf("- Files Modified: %s\n", strings.Join(out.FilesModified, ", ")))
		}
		if out.TestResults != nil {
			sb.WriteString(fmt.Sprintf("- Tests: total=%d passed=%d failed=%d lint=%v\n",
				out.TestResults.Total, out.TestResults.Passed, out.TestResults.Failed, out.TestResults.LintPassed))
		}
		if out.Data != nil {
			if v, ok := out.Data["matched_pattern_skills"]; ok {
				sb.WriteString(fmt.Sprintf("- Pattern Skills: %v\n", v))
			}
			if v, ok := out.Data["knowledge_recall_hits"]; ok {
				sb.WriteString(fmt.Sprintf("- Knowledge Recall: %v\n", v))
			}
			if v, ok := out.Data["crossstack_facts_summary"]; ok {
				sb.WriteString(fmt.Sprintf("- CrossStack Facts: %v\n", v))
			}
			if v, ok := out.Data["commit_sha"]; ok {
				sb.WriteString(fmt.Sprintf("- Commit: `%v`\n", v))
			}
			if v, ok := out.Data["pr_url"]; ok {
				sb.WriteString(fmt.Sprintf("- PR: %v\n", v))
			}
		}
		sb.WriteString("\n")
	}

	if metrics != nil {
		sb.WriteString("## Metrics\n\n")
		sb.WriteString(fmt.Sprintf("- Total Tokens: %d\n", metrics.TotalTokens))
		sb.WriteString(fmt.Sprintf("- Total Cost: %.6f\n", metrics.TotalCost))
		sb.WriteString(fmt.Sprintf("- Total Duration: %d ms\n", metrics.TotalDuration))
		for _, st := range metrics.Stages {
			sb.WriteString(fmt.Sprintf("- %s: tokens=%d duration=%dms calls=%d cost=%.6f\n",
				st.Stage, st.Tokens, st.DurationMs, st.ModelCalls, st.Cost))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Human Inputs\n\n")
	if len(state.HumanInputs) == 0 {
		sb.WriteString("(none)\n")
	} else {
		keys := make([]string, 0, len(state.HumanInputs))
		for k := range state.HumanInputs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sb.WriteString(fmt.Sprintf("- `%s`: %s\n", k, state.HumanInputs[k]))
		}
	}
	return sb.String()
}

func sortedStageOutputNames(outputs map[string]*StageOutput) []string {
	order := StageNames()
	seen := map[string]bool{}
	var names []string
	for _, name := range order {
		if _, ok := outputs[name]; ok {
			names = append(names, name)
			seen[name] = true
		}
	}
	for name := range outputs {
		if !seen[name] {
			names = append(names, name)
		}
	}
	return names
}
