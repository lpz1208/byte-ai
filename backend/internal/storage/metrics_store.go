package storage

import (
	"database/sql"
	"encoding/json"
	"log"

	"github.com/super-individual/backend/internal/pipeline"
)

// MetricsDBStore persists pipeline metrics in SQLite.
// It provides the same interface as the in-memory pipeline.MetricsStore but with durability.
type MetricsDBStore struct {
	db *sql.DB
}

// NewMetricsDBStore creates a new MetricsDBStore backed by the given database.
func NewMetricsDBStore(db *sql.DB) *MetricsDBStore {
	return &MetricsDBStore{db: db}
}

// Record saves a completed pipeline's metrics.
func (s *MetricsDBStore) Record(record *pipeline.MetricsRecord) {
	if record == nil {
		return
	}

	stagesJSON, err := json.Marshal(record.Stages)
	if err != nil {
		log.Printf("[MetricsDBStore] Failed to marshal stages for pipeline %s: %v", record.PipelineID, err)
		stagesJSON = []byte("[]")
	}

	_, err = s.db.Exec(`
		INSERT OR REPLACE INTO metrics
			(pipeline_id, input, status, total_tokens, total_cost, total_duration, stages, created_at, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, record.PipelineID, record.Input, record.Status,
		record.TotalTokens, record.TotalCost, record.TotalDuration,
		string(stagesJSON), record.CreatedAt, record.CompletedAt)
	if err != nil {
		log.Printf("[MetricsDBStore] Failed to record pipeline %s: %v", record.PipelineID, err)
		return
	}

	// Insert per-stage breakdown.
	s.recordStages(record)
}

func (s *MetricsDBStore) recordStages(record *pipeline.MetricsRecord) {
	if _, err := s.db.Exec("DELETE FROM metrics_stages WHERE pipeline_id = ?", record.PipelineID); err != nil {
		log.Printf("[MetricsDBStore] Failed to clear stage metrics for pipeline %s: %v", record.PipelineID, err)
		return
	}

	for _, stage := range record.Stages {
		_, err := s.db.Exec(`
			INSERT INTO metrics_stages (pipeline_id, stage, tokens, duration_ms, cost, model_calls)
			VALUES (?, ?, ?, ?, ?, ?)
		`, record.PipelineID, stage.Stage, stage.Tokens, stage.DurationMs, stage.Cost, stage.ModelCalls)
		if err != nil {
			log.Printf("[MetricsDBStore] Failed to record stage %s for pipeline %s: %v", stage.Stage, record.PipelineID, err)
		}
	}
}

// Get returns metrics for a single pipeline.
func (s *MetricsDBStore) Get(pipelineID string) (*pipeline.MetricsRecord, bool) {
	var record pipeline.MetricsRecord
	var stagesJSON string

	err := s.db.QueryRow(`
		SELECT pipeline_id, input, status, total_tokens, total_cost, total_duration, stages, created_at, completed_at
		FROM metrics WHERE pipeline_id = ?
	`, pipelineID).Scan(
		&record.PipelineID, &record.Input, &record.Status,
		&record.TotalTokens, &record.TotalCost, &record.TotalDuration,
		&stagesJSON, &record.CreatedAt, &record.CompletedAt,
	)
	if err != nil {
		if err != sql.ErrNoRows {
			log.Printf("[MetricsDBStore] Failed to get pipeline %s: %v", pipelineID, err)
		}
		return nil, false
	}

	if err := json.Unmarshal([]byte(stagesJSON), &record.Stages); err != nil {
		log.Printf("[MetricsDBStore] Failed to unmarshal stages for pipeline %s: %v", pipelineID, err)
		record.Stages = nil
	}

	return &record, true
}

// List returns all recorded metrics, newest first.
func (s *MetricsDBStore) List() []*pipeline.MetricsRecord {
	rows, err := s.db.Query(`
		SELECT pipeline_id, input, status, total_tokens, total_cost, total_duration, stages, created_at, completed_at
		FROM metrics ORDER BY COALESCE(completed_at, created_at) DESC
	`)
	if err != nil {
		log.Printf("[MetricsDBStore] Failed to list metrics: %v", err)
		return nil
	}
	defer rows.Close()

	var records []*pipeline.MetricsRecord
	for rows.Next() {
		var record pipeline.MetricsRecord
		var stagesJSON string
		if err := rows.Scan(
			&record.PipelineID, &record.Input, &record.Status,
			&record.TotalTokens, &record.TotalCost, &record.TotalDuration,
			&stagesJSON, &record.CreatedAt, &record.CompletedAt,
		); err != nil {
			log.Printf("[MetricsDBStore] Failed to scan metrics row: %v", err)
			continue
		}
		if err := json.Unmarshal([]byte(stagesJSON), &record.Stages); err != nil {
			log.Printf("[MetricsDBStore] Failed to unmarshal stages for pipeline %s: %v", record.PipelineID, err)
			record.Stages = nil
		}
		records = append(records, &record)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[MetricsDBStore] Failed while iterating metrics: %v", err)
	}
	return records
}

// Summary returns aggregated statistics. A single SQL query replaces the old in-memory loop.
func (s *MetricsDBStore) Summary() *pipeline.MetricsSummary {
	summary := &pipeline.MetricsSummary{}

	var totalPipelines, completedPipelines, failedPipelines, totalTokens int
	var totalCost float64
	var avgDuration int64

	err := s.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(total_cost), 0.0),
			COALESCE(CAST(AVG(total_duration) AS INTEGER), 0)
		FROM metrics
	`).Scan(&totalPipelines, &completedPipelines, &failedPipelines, &totalTokens, &totalCost, &avgDuration)
	if err != nil {
		log.Printf("[MetricsDBStore] Failed to summarize metrics: %v", err)
		return summary
	}

	summary.TotalPipelines = totalPipelines
	summary.CompletedPipelines = completedPipelines
	summary.FailedPipelines = failedPipelines
	summary.TotalTokens = totalTokens
	summary.TotalCost = totalCost
	summary.AvgDurationMs = avgDuration

	if totalPipelines > 0 {
		summary.AvgTokensPerRun = totalTokens / totalPipelines
	}

	return summary
}

// Ensure MetricsDBStore satisfies the same contract as pipeline.MetricsStore.
var _ interface {
	Record(*pipeline.MetricsRecord)
	Get(string) (*pipeline.MetricsRecord, bool)
	List() []*pipeline.MetricsRecord
	Summary() *pipeline.MetricsSummary
} = (*MetricsDBStore)(nil)
