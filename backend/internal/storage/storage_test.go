package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/super-individual/backend/internal/pipeline"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

func newState(input, wsID string) *pipeline.PipelineState {
	return pipeline.NewPipelineState(input, wsID)
}

// --- PipelineDBStore ---

func TestPipelineDBStoreSaveLoad(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	state := newState("add login page", "ws-1")
	state.Status = pipeline.StatusRunning

	if err := s.Save(state); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := s.Load(state.ID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ID != state.ID {
		t.Errorf("ID = %q, want %q", loaded.ID, state.ID)
	}
	if loaded.Input != state.Input {
		t.Errorf("Input = %q, want %q", loaded.Input, state.Input)
	}
	if loaded.Status != pipeline.StatusRunning {
		t.Errorf("Status = %q, want %q", loaded.Status, pipeline.StatusRunning)
	}
}

func TestPipelineDBStoreSaveUpdates(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	state := newState("test", "")
	if err := s.Save(state); err != nil {
		t.Fatal(err)
	}

	state.Status = pipeline.StatusCompleted
	if err := s.Save(state); err != nil {
		t.Fatal(err)
	}

	loaded, _ := s.Load(state.ID)
	if loaded.Status != pipeline.StatusCompleted {
		t.Errorf("Status = %q, want completed", loaded.Status)
	}
}

func TestPipelineDBStoreList(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	s1 := newState("one", "ws-1")
	s2 := newState("two", "ws-1")
	s.Save(s1)
	s.Save(s2)

	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 {
		t.Errorf("List returned %d items, want >= 2", len(list))
	}
}

func TestPipelineDBStoreDelete(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	state := newState("delete me", "")
	s.Save(state)

	if err := s.Delete(state.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Load(state.ID); err == nil {
		t.Error("Load should fail after delete")
	}
}

func TestPipelineDBStoreListByWorkspace(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	s.Save(newState("a", "ws-a"))
	s.Save(newState("b", "ws-b"))
	s.Save(newState("c", "ws-a"))

	list, err := s.ListByWorkspace("ws-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("ListByWorkspace(ws-a) = %d items, want 2", len(list))
	}
}

func TestPipelineDBStoreLoadNotFound(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewPipelineDBStore(db)

	_, err := s.Load("nonexistent-id")
	if err == nil {
		t.Error("expected error for unknown ID")
	}
}

// --- WorkspaceDBStore ---

func TestWorkspaceDBStoreCRUD(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	s := NewWorkspaceDBStore(db)

	w := s.Create("My Project", "/tmp/project")
	if w == nil {
		t.Fatal("Create returned nil")
	}
	if w.Name != "My Project" {
		t.Errorf("Name = %q, want %q", w.Name, "My Project")
	}
	if w.Path != "/tmp/project" {
		t.Errorf("Path = %q, want %q", w.Path, "/tmp/project")
	}

	// Get
	got := s.Get(w.ID)
	if got == nil {
		t.Fatal("Get returned nil")
	}
	if got.Name != "My Project" {
		t.Errorf("Get Name = %q", got.Name)
	}

	// List
	list := s.List()
	if len(list) < 1 {
		t.Errorf("List = %d, want >= 1", len(list))
	}

	// Delete
	s.Delete(w.ID)
	if s.Get(w.ID) != nil {
		t.Error("Get should return nil after Delete")
	}
}

// --- MetricsDBStore ---

// helper: save a pipeline so metrics FK constraint is satisfied
func savePipelineForMetrics(t *testing.T, ps *PipelineDBStore, id string) {
	t.Helper()
	state := newState("test", "")
	state.ID = id
	if err := ps.Save(state); err != nil {
		t.Fatalf("Save pipeline %s: %v", id, err)
	}
}

func TestMetricsDBStoreRecordAndGet(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ps := NewPipelineDBStore(db)
	ms := NewMetricsDBStore(db)

	savePipelineForMetrics(t, ps, "pipe-1")

	record := &pipeline.MetricsRecord{
		PipelineID:    "pipe-1",
		Input:         "add page",
		Status:        "completed",
		TotalTokens:   500,
		TotalCost:     0.03,
		TotalDuration: 1200,
		CreatedAt:     time.Now(),
		CompletedAt:   time.Now(),
	}
	ms.Record(record)

	got, ok := ms.Get("pipe-1")
	if !ok {
		t.Fatal("Get should find the record")
	}
	if got.TotalTokens != 500 {
		t.Errorf("TotalTokens = %d, want 500", got.TotalTokens)
	}
}

func TestMetricsDBStoreList(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ps := NewPipelineDBStore(db)
	ms := NewMetricsDBStore(db)

	savePipelineForMetrics(t, ps, "p1")
	savePipelineForMetrics(t, ps, "p2")

	ms.Record(&pipeline.MetricsRecord{PipelineID: "p1", Input: "a", Status: "completed", CreatedAt: time.Now(), CompletedAt: time.Now()})
	ms.Record(&pipeline.MetricsRecord{PipelineID: "p2", Input: "b", Status: "failed", CreatedAt: time.Now(), CompletedAt: time.Now()})

	list := ms.List()
	if len(list) < 2 {
		t.Errorf("List = %d, want >= 2", len(list))
	}
}

func TestMetricsDBStoreSummary(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ps := NewPipelineDBStore(db)
	ms := NewMetricsDBStore(db)

	savePipelineForMetrics(t, ps, "p1")
	savePipelineForMetrics(t, ps, "p2")

	ms.Record(&pipeline.MetricsRecord{PipelineID: "p1", Input: "a", Status: "completed", TotalTokens: 100, TotalCost: 0.01, TotalDuration: 500, CreatedAt: time.Now(), CompletedAt: time.Now()})
	ms.Record(&pipeline.MetricsRecord{PipelineID: "p2", Input: "b", Status: "completed", TotalTokens: 200, TotalCost: 0.02, TotalDuration: 1000, CreatedAt: time.Now(), CompletedAt: time.Now()})

	summary := ms.Summary()
	if summary == nil {
		t.Fatal("Summary should not be nil")
	}
	if summary.TotalPipelines < 2 {
		t.Errorf("TotalPipelines = %d, want >= 2", summary.TotalPipelines)
	}
	if summary.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", summary.TotalTokens)
	}
}

func TestMetricsDBStoreGetNotFound(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ms := NewMetricsDBStore(db)

	_, ok := ms.Get("nonexistent")
	if ok {
		t.Error("Get should return false for unknown ID")
	}
}

func TestMetricsDBStoreRecordNil(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ms := NewMetricsDBStore(db)
	// Should not panic
	ms.Record(nil)
}
