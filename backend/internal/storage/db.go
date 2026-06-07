package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// schemaVersion tracks the current database schema version for migrations.
const schemaVersion = 1

// Open creates or opens an SQLite database at the given path, runs any pending
// migrations, and returns a ready-to-use *sql.DB.
func Open(dbPath string) (*sql.DB, error) {
	// Ensure the parent directory exists.
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// SQLite pragmas for performance and safety.
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
		"PRAGMA synchronous=NORMAL",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to set pragma %q: %w", p, err)
		}
	}

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	return db, nil
}

// migrate runs schema migrations to bring the database up to the current version.
func migrate(db *sql.DB) error {
	// Create schema_version table if it doesn't exist.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}

	// Read current version. COALESCE returns 0 when the table is empty (NULL).
	var currentVersion int
	row := db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version")
	if err := row.Scan(&currentVersion); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	// Apply migrations in order.
	migrations := []func(*sql.Tx) error{
		migrateV1, // initial schema
	}

	for i, m := range migrations {
		targetVersion := i + 1
		if currentVersion >= targetVersion {
			continue
		}

		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration v%d: %w", targetVersion, err)
		}

		if err := m(tx); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration v%d: %w", targetVersion, err)
		}

		if _, err := tx.Exec("INSERT INTO schema_version (version) VALUES (?)", targetVersion); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration v%d: %w", targetVersion, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration v%d: %w", targetVersion, err)
		}
	}

	return nil
}

// migrateV1 creates the initial schema with all tables.
func migrateV1(tx *sql.Tx) error {
	stmts := []string{
		// Pipelines table — the core domain object.
		`CREATE TABLE IF NOT EXISTS pipelines (
			id              TEXT PRIMARY KEY,
			status          TEXT NOT NULL DEFAULT 'pending',
			current_stage   TEXT NOT NULL DEFAULT '',
			input           TEXT NOT NULL DEFAULT '',
			stage_outputs   TEXT NOT NULL DEFAULT '{}',
			human_inputs    TEXT NOT NULL DEFAULT '{}',
			active_stages   TEXT NOT NULL DEFAULT '[]',
			replay_events   TEXT NOT NULL DEFAULT '[]',
			fix_loop_count  INTEGER NOT NULL DEFAULT 0,
			workspace_id    TEXT NOT NULL DEFAULT '',
			error           TEXT NOT NULL DEFAULT '',
			created_at      DATETIME NOT NULL,
			updated_at      DATETIME NOT NULL,
			completed_at    DATETIME
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pipelines_status ON pipelines(status)`,
		`CREATE INDEX IF NOT EXISTS idx_pipelines_workspace ON pipelines(workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_pipelines_created_at ON pipelines(created_at DESC)`,

		// Workspaces table.
		`CREATE TABLE IF NOT EXISTS workspaces (
			id         TEXT PRIMARY KEY,
			name       TEXT NOT NULL,
			path       TEXT NOT NULL,
			created_at DATETIME NOT NULL
		)`,

		// Metrics table — one row per pipeline run.
		`CREATE TABLE IF NOT EXISTS metrics (
			pipeline_id    TEXT PRIMARY KEY REFERENCES pipelines(id) ON DELETE CASCADE,
			input          TEXT NOT NULL DEFAULT '',
			status         TEXT NOT NULL DEFAULT '',
			total_tokens   INTEGER NOT NULL DEFAULT 0,
			total_cost     REAL NOT NULL DEFAULT 0.0,
			total_duration INTEGER NOT NULL DEFAULT 0,
			stages         TEXT NOT NULL DEFAULT '[]',
			created_at     DATETIME NOT NULL,
			completed_at   DATETIME
		)`,
		`CREATE INDEX IF NOT EXISTS idx_metrics_completed_at ON metrics(completed_at DESC)`,

		// Metrics stages — per-stage breakdown for richer queries.
		`CREATE TABLE IF NOT EXISTS metrics_stages (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			pipeline_id TEXT NOT NULL REFERENCES metrics(pipeline_id) ON DELETE CASCADE,
			stage       TEXT NOT NULL,
			tokens      INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			cost        REAL NOT NULL DEFAULT 0.0,
			model_calls INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_metrics_stages_pipeline ON metrics_stages(pipeline_id)`,

		// Knowledge entries — structured metadata for search.
		`CREATE TABLE IF NOT EXISTS knowledge_entries (
			id               INTEGER PRIMARY KEY AUTOINCREMENT,
			workspace_id     TEXT NOT NULL DEFAULT '',
			pipeline_id      TEXT NOT NULL DEFAULT '',
			requirement_type TEXT NOT NULL DEFAULT '',
			complexity       TEXT NOT NULL DEFAULT '',
			user_input       TEXT NOT NULL DEFAULT '',
			solution_pattern TEXT NOT NULL DEFAULT '',
			files_modified   TEXT NOT NULL DEFAULT '[]',
			full_content     TEXT NOT NULL DEFAULT '',
			created_at       DATETIME NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_knowledge_workspace ON knowledge_entries(workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_knowledge_type ON knowledge_entries(requirement_type)`,

		// FTS5 virtual table for full-text knowledge search.
		`CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(
			user_input,
			solution_pattern,
			files_modified,
			content='knowledge_entries',
			content_rowid='id',
			tokenize='unicode61'
		)`,
	}

	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("exec %q: %w", stmt[:60], err)
		}
	}

	return nil
}
