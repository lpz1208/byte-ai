package tool

import "sync"

// FileLock provides file-level mutual exclusion to prevent concurrent
// writes/edit to the same file from different goroutines (e.g.,
// multiple ReAct Agent steps).
//
// Usage:
//
//	unlock := fileLock.Lock("path/to/file.go")
//	defer unlock()
type FileLock struct {
	mu      sync.Mutex
	locks   map[string]*sync.Mutex
}

var fileLock = &FileLock{
	locks: make(map[string]*sync.Mutex),
}

// Lock acquires an exclusive lock for the given file path.
// Returns an unlock function. The caller MUST defer unlock().
func LockFile(filePath string) func() {
	fileLock.mu.Lock()
	mu, ok := fileLock.locks[filePath]
	if !ok {
		mu = &sync.Mutex{}
		fileLock.locks[filePath] = mu
	}
	fileLock.mu.Unlock()

	mu.Lock()
	return func() {
		mu.Unlock()
	}
}
