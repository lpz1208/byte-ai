package eino

import (
	"log"
	"sync"
	"time"
)

// PipelineMetrics aggregates token usage and timing across all model calls.
type PipelineMetrics struct {
	TotalTokens   int                    `json:"total_tokens"`
	TotalDuration int64                  `json:"total_duration_ms"`
	TotalCost     float64                `json:"total_cost"`
	StageMetrics  map[string]*StageMetric `json:"stage_metrics"`
}

// StageMetric holds per-stage observability data.
type StageMetric struct {
	Stage      string `json:"stage"`
	Tokens     int    `json:"tokens"`
	DurationMs int64  `json:"duration_ms"`
	Cost       float64 `json:"cost"`
	ModelCalls int    `json:"model_calls"`
}

// ObserveCallback tracks token usage and latency for model calls.
type ObserveCallback struct {
	mu         sync.Mutex
	pipelineID string
	metrics    *PipelineMetrics
}

// NewObserveCallback creates a callback tracker for a pipeline run.
func NewObserveCallback(pipelineID string) *ObserveCallback {
	return &ObserveCallback{
		pipelineID: pipelineID,
		metrics: &PipelineMetrics{
			StageMetrics: make(map[string]*StageMetric),
		},
	}
}

// Metrics returns the accumulated metrics.
func (c *ObserveCallback) Metrics() *PipelineMetrics {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.metrics
}

// RecordCall records a model call with token usage and duration.
func (c *ObserveCallback) RecordCall(stage string, tokens int, duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	metric, ok := c.metrics.StageMetrics[stage]
	if !ok {
		metric = &StageMetric{Stage: stage}
		c.metrics.StageMetrics[stage] = metric
	}

	metric.ModelCalls++
	metric.Tokens += tokens
	ms := duration.Milliseconds()
	metric.DurationMs += ms
	metric.Cost = float64(metric.Tokens) * 0.00001

	c.metrics.TotalTokens += tokens
	c.metrics.TotalDuration += ms
	c.metrics.TotalCost = float64(c.metrics.TotalTokens) * 0.00001

	log.Printf("[Observe] stage=%s tokens=%d duration=%dms cost=$%.4f",
		stage, tokens, ms, metric.Cost)
}
