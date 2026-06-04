package tool

import "sync"

// FileTracker records file paths that were successfully written or edited by
// tools during a ReAct Agent session. The generate stage creates a tracker,
// passes it to the tool set, and reads the tracked files after the agent
// finishes so the develop stage knows which files already exist on disk.
type FileTracker struct {
	mu    sync.Mutex
	files map[string]bool
}

// NewFileTracker creates a FileTracker ready to record paths.
func NewFileTracker() *FileTracker {
	return &FileTracker{files: make(map[string]bool)}
}

// Record adds a file path to the tracker. Safe for concurrent use.
func (t *FileTracker) Record(path string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.files[path] = true
	t.mu.Unlock()
}

// Files returns all recorded file paths in deterministic order.
func (t *FileTracker) Files() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	result := make([]string, 0, len(t.files))
	for p := range t.files {
		result = append(result, p)
	}
	return result
}

// Has reports whether a path has been recorded.
func (t *FileTracker) Has(path string) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.files[path]
}
