package pipeline

// Complexity levels for adaptive pipeline stage selection.
const (
	ComplexityTrivial = "trivial"
	ComplexitySimple  = "simple"
	ComplexityNormal  = "normal"
	ComplexityComplex = "complex"
)

// complexityStages maps each complexity level to the stages that should run.
// Trivial:  3 stages  - clarify -> generate -> develop
// Simple:   5 stages  - clarify -> plan -> generate -> develop -> test
// Normal:   7 stages  - clarify -> design -> plan -> locate -> generate -> develop -> test
// Complex: all 10 stages
var complexityStages = map[string][]string{
	ComplexityTrivial: {"clarify", "generate", "develop"},
	ComplexitySimple:  {"clarify", "plan", "generate", "develop", "test"},
	ComplexityNormal:  {"clarify", "design", "plan", "locate", "generate", "develop", "test"},
	ComplexityComplex: StageNames(),
}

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
	case ComplexityTrivial, ComplexitySimple, ComplexityNormal, ComplexityComplex:
		return complexity
	default:
		return ComplexityNormal
	}
}

// GetActiveStages returns the ordered list of stage names for the given
// complexity level. Returns the normal set for unrecognised levels.
func GetActiveStages(complexity string) []string {
	stages, ok := complexityStages[complexity]
	if !ok {
		return complexityStages[ComplexityNormal]
	}

	// Return a copy so callers cannot mutate the package-level slice.
	out := make([]string, len(stages))
	copy(out, stages)
	return out
}
