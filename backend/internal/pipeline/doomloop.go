package pipeline

import "sync"

// DoomLoopDetector detects when the LLM falls into a repetitive loop,
// calling the same tool with the same parameters multiple times.
// Inspired by OpenCode's doom loop detection: if the last N tool calls
// are identical, the LLM is stuck and needs a nudge.
type DoomLoopDetector struct {
	mu         sync.Mutex
	history    []ToolInvocation
	windowSize int // how many recent invocations to examine
	threshold  int // how many identical calls within the window trigger detection
}

// ToolInvocation records a single tool call for doom loop analysis.
type ToolInvocation struct {
	ToolName string
	Params   string // JSON-serialized parameters
}

// NewDoomLoopDetector creates a detector with sensible defaults:
// window of 5 recent calls, threshold of 3 identical calls.
func NewDoomLoopDetector() *DoomLoopDetector {
	return &DoomLoopDetector{
		windowSize: 5,
		threshold:  3,
	}
}

// Record adds a tool invocation to the history.
// The history is bounded to 2× windowSize to prevent unbounded growth.
func (d *DoomLoopDetector) Record(toolName, params string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.history = append(d.history, ToolInvocation{ToolName: toolName, Params: params})
	// Trim to prevent unbounded growth
	if len(d.history) > d.windowSize*2 {
		d.history = d.history[len(d.history)-d.windowSize:]
	}
}

// IsDoomLoop returns true if the recent invocations indicate the LLM
// is stuck in a repetitive loop. It checks whether the most recent
// invocation appears at least threshold times within the last windowSize
// invocations.
func (d *DoomLoopDetector) IsDoomLoop() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	n := len(d.history)
	if n < d.threshold {
		return false
	}

	// Look at the last windowSize entries
	start := n - d.windowSize
	if start < 0 {
		start = 0
	}
	window := d.history[start:]

	// Check the most recent invocation against the window
	latest := d.history[n-1]
	count := 0
	for _, inv := range window {
		if inv.ToolName == latest.ToolName && inv.Params == latest.Params {
			count++
		}
	}
	return count >= d.threshold
}

// DoomLoopMessage returns a human-readable description of the detected loop,
// suitable for injecting into the LLM's context to prompt a different approach.
// Returns empty string if no doom loop is detected.
func (d *DoomLoopDetector) DoomLoopMessage() string {
	if d == nil || !d.IsDoomLoop() {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.history) == 0 {
		return ""
	}
	latest := d.history[len(d.history)-1]
	return "Doom loop detected: you have called " + latest.ToolName +
		" with the same parameters " + string(rune('0'+d.threshold)) +
		"+ times. Try a fundamentally different approach."
}
