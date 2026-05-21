package pipeline

import "fmt"

// FixLoopState tracks retry attempts when tests fail and the pipeline
// tries to automatically fix the generated code.
type FixLoopState struct {
	MaxIterations    int    `json:"max_iterations"`
	CurrentIteration int    `json:"current_iteration"`
	LastError        string `json:"last_error,omitempty"`
	LastFix          string `json:"last_fix,omitempty"`
}

// NewFixLoopState creates a FixLoopState with the given maximum number
// of iterations. maxIter must be >= 1.
func NewFixLoopState(maxIter int) *FixLoopState {
	if maxIter < 1 {
		maxIter = 3
	}
	return &FixLoopState{
		MaxIterations: maxIter,
	}
}

// ShouldRetry returns true if the loop has not exhausted its iteration budget.
func (s *FixLoopState) ShouldRetry() bool {
	return s.CurrentIteration < s.MaxIterations
}

// RecordAttempt increments the iteration counter and records the error
// message and fix description from the latest attempt.
func (s *FixLoopState) RecordAttempt(errorMsg, fix string) {
	s.CurrentIteration++
	s.LastError = errorMsg
	s.LastFix = fix
}

// BuildFixPrompt constructs a prompt fragment that informs the LLM about
// previous fix attempts so it can avoid repeating the same approach.
func (s *FixLoopState) BuildFixPrompt() string {
	if s.CurrentIteration == 0 {
		return ""
	}

	prompt := fmt.Sprintf(
		"This is fix attempt %d of %d.\nPrevious error:\n%s\nPrevious fix applied:\n%s\n",
		s.CurrentIteration, s.MaxIterations,
		s.LastError, s.LastFix,
	)

	if s.CurrentIteration >= s.MaxIterations-1 {
		prompt += "\nWARNING: This is the last allowed attempt. Try a fundamentally different approach.\n"
	}

	return prompt
}
