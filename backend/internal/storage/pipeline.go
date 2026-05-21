package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/super-individual/backend/internal/model"
)

// PipelineStore handles pipeline persistence
type PipelineStore struct {
	dir string
	mu  sync.RWMutex
}

// NewPipelineStore creates a new pipeline store
func NewPipelineStore(dir string) (*PipelineStore, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create pipeline directory: %w", err)
	}
	return &PipelineStore{dir: dir}, nil
}

// Save saves a pipeline to disk
func (s *PipelineStore) Save(pipeline *model.Pipeline) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.MarshalIndent(pipeline, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal pipeline: %w", err)
	}

	path := s.path(pipeline.ID)
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write pipeline file: %w", err)
	}

	return nil
}

// Load loads a pipeline from disk
func (s *PipelineStore) Load(id string) (*model.Pipeline, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	path := s.path(id)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read pipeline file: %w", err)
	}

	var pipeline model.Pipeline
	if err := json.Unmarshal(data, &pipeline); err != nil {
		return nil, fmt.Errorf("failed to unmarshal pipeline: %w", err)
	}

	return &pipeline, nil
}

// List lists all pipelines
func (s *PipelineStore) List() ([]*model.Pipeline, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read pipeline directory: %w", err)
	}

	var pipelines []*model.Pipeline
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			continue
		}

		var pipeline model.Pipeline
		if err := json.Unmarshal(data, &pipeline); err != nil {
			continue
		}

		pipelines = append(pipelines, &pipeline)
	}

	return pipelines, nil
}

// Delete deletes a pipeline from disk
func (s *PipelineStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	path := s.path(id)
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("failed to delete pipeline file: %w", err)
	}

	return nil
}

// path returns the file path for a pipeline
func (s *PipelineStore) path(id string) string {
	return filepath.Join(s.dir, id+".json")
}
