package pipeline

import "github.com/super-individual/backend/internal/skill"

// Complexity levels for adaptive pipeline stage selection.
const (
	ComplexityAnalysis = "analysis"
	ComplexityTrivial  = "trivial"
	ComplexitySimple   = "simple"
	ComplexityNormal   = "normal"
	ComplexityComplex  = "complex"
)

// AssessComplexity reads the complexity assessment from the clarify stage output.
// It looks for the "complexity" key in the output's Data map. If missing or
// unrecognised it falls back to ComplexityNormal.
func AssessComplexity(result *StageOutput) string {
	if result == nil || result.Data == nil {
		return ComplexityNormal
	}

	raw, ok := result.Data["complexity"]
	if !ok {
		return ComplexityNormal
	}

	complexity, ok := raw.(string)
	if !ok {
		return ComplexityNormal
	}

	switch complexity {
	case ComplexityAnalysis, ComplexityTrivial, ComplexitySimple, ComplexityNormal, ComplexityComplex:
		return complexity
	default:
		return ComplexityNormal
	}
}

// GetActiveStages returns the ordered list of stage names for the given
// complexity level. When a skill registry is provided it uses the YAML-defined
// complexity filtering; otherwise it falls back to the hardcoded mapping.
func GetActiveStages(complexity string) []string {
	return GetActiveStagesFromSkills(nil, complexity)
}

// GetActiveStagesFromSkills returns stage names filtered by complexity using
// skill YAML metadata when available. Falls back to the hardcoded mapping
// when the registry is nil or returns no results.
func GetActiveStagesFromSkills(registry *skill.Registry, complexity string) []string {
	// Try skill registry first.
	if registry != nil {
		names := registry.StageNamesForComplexity(complexity)
		if len(names) > 0 {
			return names
		}
	}

	// Fallback: hardcoded complexity-to-stages mapping.
	return complexityStagesFallback(complexity)
}

// complexityStagesFallback provides the legacy hardcoded mapping as a safety net
// when no skill registry is available.
func complexityStagesFallback(complexity string) []string {
	// Build stages from registered factories in canonical order.
	// We replicate the original logic for each complexity level.
	allStages := RegisteredStageNamesSorted(nil)

	// Map defines which stages to EXCLUDE for each complexity.
	switch complexity {
	case ComplexityAnalysis:
		return filterStages(allStages, map[string]bool{
			"coordinate": true, "design": true, "plan": true,
			"locate": true, "generate": true, "develop": true,
			"test": true, "review": true, "deploy": true,
		})
	case ComplexityTrivial, ComplexitySimple:
		return filterStages(allStages, map[string]bool{
			"coordinate": true, "design": true,
		})
	case ComplexityNormal:
		return filterStages(allStages, map[string]bool{
			"coordinate": true,
		})
	default: // complex and unknown → all stages
		return allStages
	}
}

func filterStages(all []string, exclude map[string]bool) []string {
	var out []string
	for _, s := range all {
		if !exclude[s] {
			out = append(out, s)
		}
	}
	return out
}
