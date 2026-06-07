package pipeline

import (
	"fmt"
	"sync"
	"time"
)

// MetricsRecord holds observability data for a single pipeline run.
type MetricsRecord struct {
	PipelineID    string         `json:"pipeline_id"`
	Input         string         `json:"input"`
	Status        string         `json:"status"`
	TotalTokens   int            `json:"total_tokens"`
	TotalCost     float64        `json:"total_cost"`
	TotalDuration int64          `json:"total_duration_ms"`
	Stages        []MetricsStage `json:"stages"`
	CreatedAt     time.Time      `json:"created_at"`
	CompletedAt   time.Time      `json:"completed_at"`
}

// MetricsStage holds per-stage observability data.
type MetricsStage struct {
	Stage      string  `json:"stage"`
	Tokens     int     `json:"tokens"`
	DurationMs int64   `json:"duration_ms"`
	Cost       float64 `json:"cost"`
	ModelCalls int     `json:"model_calls"`
}

// MetricsSummary holds aggregated statistics across all pipelines.
type MetricsSummary struct {
	TotalPipelines     int     `json:"total_pipelines"`
	CompletedPipelines int     `json:"completed_pipelines"`
	FailedPipelines    int     `json:"failed_pipelines"`
	TotalTokens        int     `json:"total_tokens"`
	TotalCost          float64 `json:"total_cost"`
	AvgDurationMs      int64   `json:"avg_duration_ms"`
	AvgTokensPerRun    int     `json:"avg_tokens_per_run"`
}

// MetricsStore stores pipeline metrics in memory.
type MetricsStore struct {
	mu      sync.RWMutex
	records map[string]*MetricsRecord
}

// NewMetricsStore creates a new MetricsStore.
func NewMetricsStore() *MetricsStore {
	return &MetricsStore{
		records: make(map[string]*MetricsRecord),
	}
}

// Record saves a completed pipeline's metrics.
func (s *MetricsStore) Record(record *MetricsRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[record.PipelineID] = record
}

// Get returns metrics for a single pipeline.
func (s *MetricsStore) Get(pipelineID string) (*MetricsRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[pipelineID]
	return r, ok
}

// List returns all recorded metrics, newest first.
func (s *MetricsStore) List() []*MetricsRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*MetricsRecord, 0, len(s.records))
	for _, r := range s.records {
		result = append(result, r)
	}
	// Sort by completion time, newest first.
	for i := 0; i < len(result); i++ {
		for j := i + 1; j < len(result); j++ {
			if result[j].CompletedAt.After(result[i].CompletedAt) {
				result[i], result[j] = result[j], result[i]
			}
		}
	}
	return result
}

// Summary returns aggregated statistics.
func (s *MetricsStore) Summary() *MetricsSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	summary := &MetricsSummary{}
	var totalDuration int64

	for _, r := range s.records {
		summary.TotalPipelines++
		summary.TotalTokens += r.TotalTokens
		summary.TotalCost += r.TotalCost
		totalDuration += r.TotalDuration

		if r.Status == "completed" {
			summary.CompletedPipelines++
		} else if r.Status == "failed" {
			summary.FailedPipelines++
		}
	}

	if summary.TotalPipelines > 0 {
		summary.AvgDurationMs = totalDuration / int64(summary.TotalPipelines)
		summary.AvgTokensPerRun = summary.TotalTokens / summary.TotalPipelines
	}

	_ = fmt.Sprintf("%.4f", summary.TotalCost)

	return summary
}
