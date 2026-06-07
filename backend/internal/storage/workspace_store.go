package storage

import (
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/super-individual/backend/internal/wsmanager"
)

// WorkspaceDBStore persists workspace metadata in SQLite.
// It provides the same interface as wsmanager.Manager so it can be a drop-in replacement.
type WorkspaceDBStore struct {
	db *sql.DB
	mu sync.RWMutex
}

// NewWorkspaceDBStore creates a new WorkspaceDBStore backed by the given database.
func NewWorkspaceDBStore(db *sql.DB) *WorkspaceDBStore {
	return &WorkspaceDBStore{db: db}
}

// Create adds a new workspace and returns it.
func (s *WorkspaceDBStore) Create(name, path string) *wsmanager.Workspace {
	s.mu.Lock()
	defer s.mu.Unlock()

	var maxID int
	row := s.db.QueryRow("SELECT MAX(CAST(SUBSTR(id, 4) AS INTEGER)) FROM workspaces WHERE id LIKE 'ws-%'")
	if err := row.Scan(&maxID); err != nil && err != sql.ErrNoRows {
		maxID = 0
	}

	w := &wsmanager.Workspace{
		ID:        fmt.Sprintf("ws-%d", maxID+1),
		Name:      name,
		Path:      path,
		CreatedAt: time.Now(),
	}

	_, err := s.db.Exec(
		"INSERT INTO workspaces (id, name, path, created_at) VALUES (?, ?, ?, ?)",
		w.ID, w.Name, w.Path, w.CreatedAt,
	)
	if err != nil {
		log.Printf("[WorkspaceDBStore] Failed to create workspace: %v", err)
		return nil
	}

	return w
}

// List returns all workspaces sorted by creation time, newest first.
func (s *WorkspaceDBStore) List() []*wsmanager.Workspace {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query("SELECT id, name, path, created_at FROM workspaces ORDER BY created_at DESC")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var list []*wsmanager.Workspace
	for rows.Next() {
		var w wsmanager.Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.Path, &w.CreatedAt); err != nil {
			continue
		}
		list = append(list, &w)
	}
	return list
}

// Get returns a workspace by ID, or nil if not found.
func (s *WorkspaceDBStore) Get(id string) *wsmanager.Workspace {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var w wsmanager.Workspace
	err := s.db.QueryRow(
		"SELECT id, name, path, created_at FROM workspaces WHERE id = ?", id,
	).Scan(&w.ID, &w.Name, &w.Path, &w.CreatedAt)
	if err != nil {
		return nil
	}
	return &w
}

// Delete removes a workspace record from the database.
func (s *WorkspaceDBStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result, err := s.db.Exec("DELETE FROM workspaces WHERE id = ?", id)
	if err != nil {
		log.Printf("[WorkspaceDBStore] Failed to delete workspace %s: %v", id, err)
		return
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		log.Printf("[WorkspaceDBStore] WARNING delete: workspace not found: id=%s", id)
		return
	}
	log.Printf("[WorkspaceDBStore] ✓ workspace deleted: id=%s", id)
}

// MigrateWorkspacesFromJSON performs a one-time import of existing workspaces.json
// into the SQLite database.
func MigrateWorkspacesFromJSON(db *sql.DB, dataDir string) (int, error) {
	// Use old file-based manager to load data.
	oldMgr := wsmanager.NewManager(dataDir)
	list := oldMgr.List()
	if len(list) == 0 {
		return 0, nil
	}

	count := 0
	for _, w := range list {
		if w == nil {
			continue
		}
		// Check if already exists.
		var existing string
		err := db.QueryRow("SELECT id FROM workspaces WHERE id = ?", w.ID).Scan(&existing)
		if err == nil {
			continue
		}
		_, err = db.Exec(
			"INSERT INTO workspaces (id, name, path, created_at) VALUES (?, ?, ?, ?)",
			w.ID, w.Name, w.Path, w.CreatedAt,
		)
		if err != nil {
			continue
		}
		count++
	}

	return count, nil
}
