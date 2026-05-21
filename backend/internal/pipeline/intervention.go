package pipeline

import "sync"

// InterventionManager tracks pending human intervention points across
// concurrent pipeline executions.
type InterventionManager struct {
	mu      sync.RWMutex
	pending map[string]*InterventionPoint
}

// NewInterventionManager creates a ready-to-use InterventionManager.
func NewInterventionManager() *InterventionManager {
	return &InterventionManager{
		pending: make(map[string]*InterventionPoint),
	}
}

// SetPending records a pending intervention for the given pipeline ID.
func (m *InterventionManager) SetPending(pipelineID string, point *InterventionPoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending[pipelineID] = point
}

// GetPending returns the intervention point for a pipeline, or nil if
// there is none.
func (m *InterventionManager) GetPending(pipelineID string) *InterventionPoint {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pending[pipelineID]
}

// ClearPending removes any pending intervention for the given pipeline.
func (m *InterventionManager) ClearPending(pipelineID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pending, pipelineID)
}

// HasPending returns true when the specified pipeline has an unresolved
// intervention point.
func (m *InterventionManager) HasPending(pipelineID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.pending[pipelineID]
	return ok
}
