package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/super-individual/backend/internal/pipeline"
)

// PipelineDBStore persists pipeline.PipelineState objects in SQLite.
// It provides the same interface as the file-based pipeline.PipelineStore.
type PipelineDBStore struct {
	db *sql.DB
}

// NewPipelineDBStore creates a new PipelineDBStore backed by the given database.
func NewPipelineDBStore(db *sql.DB) *PipelineDBStore {
	return &PipelineDBStore{db: db}
}

// Save persists the pipeline state to SQLite.
func (s *PipelineDBStore) Save(state *pipeline.PipelineState) error {
	if state == nil {
		return fmt.Errorf("cannot save nil PipelineState")
	}

	stageOutputsJSON, err := json.Marshal(state.StageOutputs)
	if err != nil {
		return fmt.Errorf("marshal stage_outputs: %w", err)
	}
	humanInputsJSON, err := json.Marshal(state.HumanInputs)
	if err != nil {
		return fmt.Errorf("marshal human_inputs: %w", err)
	}
	activeStagesJSON, err := json.Marshal(state.ActiveStages)
	if err != nil {
		return fmt.Errorf("marshal active_stages: %w", err)
	}
	replayEventsJSON, err := json.Marshal(state.ReplayEvents)
	if err != nil {
		return fmt.Errorf("marshal replay_events: %w", err)
	}

	_, err = s.db.Exec(`
		INSERT INTO pipelines (id, status, current_stage, input, stage_outputs, human_inputs,
		                       active_stages, replay_events, fix_loop_count, workspace_id,
		                       error, created_at, updated_at, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			current_stage = excluded.current_stage,
			input = excluded.input,
			stage_outputs = excluded.stage_outputs,
			human_inputs = excluded.human_inputs,
			active_stages = excluded.active_stages,
			replay_events = excluded.replay_events,
			fix_loop_count = excluded.fix_loop_count,
			workspace_id = excluded.workspace_id,
			error = excluded.error,
			updated_at = excluded.updated_at,
			completed_at = CASE
				WHEN excluded.status IN ('completed', 'failed', 'aborted') THEN excluded.updated_at
				ELSE pipelines.completed_at
			END
	`, state.ID, string(state.Status), state.CurrentStage, state.Input,
		string(stageOutputsJSON), string(humanInputsJSON),
		string(activeStagesJSON), string(replayEventsJSON),
		state.FixLoopCount, state.WorkspaceID, state.Error,
		state.CreatedAt, state.UpdatedAt)

	if err != nil {
		return fmt.Errorf("save pipeline state: %w", err)
	}
	return nil
}

// Load reads a PipelineState by ID.
func (s *PipelineDBStore) Load(id string) (*pipeline.PipelineState, error) {
	var state pipeline.PipelineState
	var statusStr string
	var stageOutputsJSON, humanInputsJSON, activeStagesJSON, replayEventsJSON string
	var completedAt sql.NullTime

	err := s.db.QueryRow(`
		SELECT id, status, current_stage, input, stage_outputs, human_inputs,
		       active_stages, replay_events, fix_loop_count, workspace_id,
		       error, created_at, updated_at, completed_at
		FROM pipelines WHERE id = ?
	`, id).Scan(
		&state.ID, &statusStr, &state.CurrentStage, &state.Input,
		&stageOutputsJSON, &humanInputsJSON,
		&activeStagesJSON, &replayEventsJSON,
		&state.FixLoopCount, &state.WorkspaceID, &state.Error,
		&state.CreatedAt, &state.UpdatedAt, &completedAt,
	)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("pipeline not found: %s", id)
	}
	if err != nil {
		return nil, fmt.Errorf("load pipeline: %w", err)
	}

	state.Status = pipeline.PipelineStatus(statusStr)

	if err := json.Unmarshal([]byte(stageOutputsJSON), &state.StageOutputs); err != nil {
		state.StageOutputs = make(map[string]*pipeline.StageOutput)
	}
	if err := json.Unmarshal([]byte(humanInputsJSON), &state.HumanInputs); err != nil {
		state.HumanInputs = make(map[string]string)
	}
	if err := json.Unmarshal([]byte(activeStagesJSON), &state.ActiveStages); err != nil {
		state.ActiveStages = nil
	}
	if err := json.Unmarshal([]byte(replayEventsJSON), &state.ReplayEvents); err != nil {
		state.ReplayEvents = nil
	}

	_ = completedAt
	return &state, nil
}

// List returns all pipeline states, newest first.
func (s *PipelineDBStore) List() ([]*pipeline.PipelineState, error) {
	rows, err := s.db.Query(`
		SELECT id, status, current_stage, input, stage_outputs, human_inputs,
		       active_stages, replay_events, fix_loop_count, workspace_id,
		       error, created_at, updated_at, completed_at
		FROM pipelines ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list pipelines: %w", err)
	}
	defer rows.Close()

	return scanPipelineStates(rows)
}

// ListByWorkspace returns pipeline states filtered by workspace_id.
// This replaces the old load-all-then-filter-in-memory pattern with a single SQL query.
func (s *PipelineDBStore) ListByWorkspace(workspaceID string) ([]*pipeline.PipelineState, error) {
	rows, err := s.db.Query(`
		SELECT id, status, current_stage, input, stage_outputs, human_inputs,
		       active_stages, replay_events, fix_loop_count, workspace_id,
		       error, created_at, updated_at, completed_at
		FROM pipelines WHERE workspace_id = ? ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list pipelines by workspace: %w", err)
	}
	defer rows.Close()

	states, err := scanPipelineStates(rows)
	if err != nil {
		return nil, err
	}
	if states == nil {
		states = make([]*pipeline.PipelineState, 0)
	}
	return states, nil
}

// Delete removes a pipeline state by ID.
func (s *PipelineDBStore) Delete(id string) error {
	_, err := s.db.Exec("DELETE FROM pipelines WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete pipeline: %w", err)
	}
	return nil
}

// scanPipelineStates is a helper to scan multiple pipeline rows.
func scanPipelineStates(rows *sql.Rows) ([]*pipeline.PipelineState, error) {
	var states []*pipeline.PipelineState
	for rows.Next() {
		var state pipeline.PipelineState
		var statusStr string
		var stageOutputsJSON, humanInputsJSON, activeStagesJSON, replayEventsJSON string
		var completedAt sql.NullTime

		err := rows.Scan(
			&state.ID, &statusStr, &state.CurrentStage, &state.Input,
			&stageOutputsJSON, &humanInputsJSON,
			&activeStagesJSON, &replayEventsJSON,
			&state.FixLoopCount, &state.WorkspaceID, &state.Error,
			&state.CreatedAt, &state.UpdatedAt, &completedAt,
		)
		if err != nil {
			continue
		}

		state.Status = pipeline.PipelineStatus(statusStr)

		if err := json.Unmarshal([]byte(stageOutputsJSON), &state.StageOutputs); err != nil {
			state.StageOutputs = make(map[string]*pipeline.StageOutput)
		}
		if err := json.Unmarshal([]byte(humanInputsJSON), &state.HumanInputs); err != nil {
			state.HumanInputs = make(map[string]string)
		}
		if err := json.Unmarshal([]byte(activeStagesJSON), &state.ActiveStages); err != nil {
			state.ActiveStages = nil
		}
		if err := json.Unmarshal([]byte(replayEventsJSON), &state.ReplayEvents); err != nil {
			state.ReplayEvents = nil
		}

		_ = completedAt
		states = append(states, &state)
	}
	return states, nil
}

// MigrateFromFiles performs a one-time import of existing JSON pipeline files
// into the SQLite database. Files that already exist in the database (by ID)
// are skipped.
func MigratePipelinesFromFiles(db *sql.DB, dir string) (int, error) {
	store := NewPipelineDBStore(db)

	// Use the old file-based store to read existing data.
	oldStore, err := pipeline.NewPipelineStore(dir)
	if err != nil {
		return 0, nil // no old data directory, skip migration
	}

	states, err := oldStore.List()
	if err != nil {
		return 0, nil
	}
	if len(states) == 0 {
		return 0, nil
	}

	// The DB is authoritative. Only import on the genuine first migration (DB
	// still empty); otherwise the legacy files are a stale snapshot and importing
	// them would resurrect pipelines the user already deleted.
	var dbCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM pipelines").Scan(&dbCount)
	if dbCount > 0 {
		return 0, nil
	}

	count := 0
	for _, state := range states {
		if state == nil {
			continue
		}
		// Check if already migrated.
		var existing string
		err := db.QueryRow("SELECT id FROM pipelines WHERE id = ?", state.ID).Scan(&existing)
		if err == nil {
			continue // already exists
		}
		if err := store.Save(state); err != nil {
			continue
		}
		count++
	}

	return count, nil
}

// Ensure PipelineDBStore satisfies the same contract as pipeline.PipelineStore.
var _ interface {
	Save(*pipeline.PipelineState) error
	Load(string) (*pipeline.PipelineState, error)
	List() ([]*pipeline.PipelineState, error)
	Delete(string) error
} = (*PipelineDBStore)(nil)
