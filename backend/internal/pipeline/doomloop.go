package pipeline

import (
	"fmt"
	"log"
	"sync"
)

// DoomLoopDetector detects when the LLM falls into a repetitive loop,
// calling the same tool with the same parameters multiple times.
// Inspired by OpenCode's doom loop detection: if the last N tool calls
// are identical, the LLM is stuck and needs a nudge.
type DoomLoopDetector struct {
	mu         sync.Mutex
	history    []ToolInvocation
	windowSize int // how many recent invocations to examine
	threshold  int // how many identical calls within the window trigger detection
	stepCount  int // total steps taken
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
	d.stepCount++
	d.history = append(d.history, ToolInvocation{ToolName: toolName, Params: params})
	// Trim to prevent unbounded growth
	if len(d.history) > d.windowSize*2 {
		d.history = d.history[len(d.history)-d.windowSize:]
	}
	log.Printf("[DoomLoop] step=%d tool=%s params_len=%d", d.stepCount, toolName, len(params))
}

// IsDoomLoop returns true if the recent invocations indicate the LLM
// is stuck in a repetitive loop. It checks two patterns:
//  1. Exact match: the same tool + same params appears >= threshold times
//  2. Broad match: the same tool name appears >= threshold+2 times in the window
//     (even with different params, repeating a tool 5+ times is suspicious)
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

	// Check 1: exact match (same tool + same params)
	latest := d.history[n-1]
	exactCount := 0
	for _, inv := range window {
		if inv.ToolName == latest.ToolName && inv.Params == latest.Params {
			exactCount++
		}
	}
	if exactCount >= d.threshold {
		log.Printf("[DoomLoop] 检测到精确循环: tool=%s 出现 %d/%d 次", latest.ToolName, exactCount, d.windowSize)
		return true
	}

	// Check 2: broad match (same tool name, any params, appears >= threshold+2 times)
	toolCount := 0
	for _, inv := range window {
		if inv.ToolName == latest.ToolName {
			toolCount++
		}
	}
	broadThreshold := d.threshold + 2
	if toolCount >= broadThreshold {
		log.Printf("[DoomLoop] 检测到宽泛循环: tool=%s 出现 %d/%d 次 (不同参数)", latest.ToolName, toolCount, d.windowSize)
		return true
	}

	return false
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
	return fmt.Sprintf("Doom loop detected: you have called %s repeatedly (%d steps taken so far). "+
		"STOP calling tools and produce your final text summary now. "+
		"Do not call any more tools.", latest.ToolName, d.stepCount)
}

// StepCount returns the total number of tool calls recorded.
func (d *DoomLoopDetector) StepCount() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stepCount
}
