package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// PipelineStore persists PipelineState objects to individual JSON files
// in a dedicated directory.
type PipelineStore struct {
	dir string
	mu  sync.RWMutex
}

// NewPipelineStore creates a new PipelineStore, ensuring the storage
// directory exists.
func NewPipelineStore(dir string) (*PipelineStore, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create pipeline store directory: %w", err)
	}
	return &PipelineStore{dir: dir}, nil
}

// Save serialises the pipeline state to a JSON file named <id>.json.
func (s *PipelineStore) Save(state *PipelineState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if state == nil {
		return fmt.Errorf("cannot save nil PipelineState")
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal pipeline state: %w", err)
	}

	path := s.filePath(state.ID)
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write pipeline state file: %w", err)
	}

	return nil
}

// Load reads and deserialises a PipelineState from disk by its ID.
func (s *PipelineStore) Load(id string) (*PipelineState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	path := s.filePath(id)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read pipeline state file: %w", err)
	}

	var state PipelineState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("failed to unmarshal pipeline state: %w", err)
	}

	return &state, nil
}

// List returns all stored PipelineState objects. Files that cannot be
// parsed are silently skipped.
func (s *PipelineStore) List() ([]*PipelineState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read pipeline store directory: %w", err)
	}

	var states []*PipelineState
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			continue
		}

		var state PipelineState
		if err := json.Unmarshal(data, &state); err != nil {
			continue
		}

		states = append(states, &state)
	}

	return states, nil
}

// Delete removes the stored PipelineState for the given ID.
func (s *PipelineStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	path := s.filePath(id)
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("failed to delete pipeline state file: %w", err)
	}

	return nil
}

// filePath returns the full filesystem path for a pipeline state file.
func (s *PipelineStore) filePath(id string) string {
	return filepath.Join(s.dir, id+".json")
}
