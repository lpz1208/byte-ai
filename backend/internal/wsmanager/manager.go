package wsmanager

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Workspace struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
}

type Manager struct {
	mu      sync.RWMutex
	file    string
	items   map[string]*Workspace
	nextID  int
}

func NewManager(dataDir string) *Manager {
	m := &Manager{
		file:  filepath.Join(dataDir, "workspaces.json"),
		items: make(map[string]*Workspace),
	}
	m.load()
	return m
}

func (m *Manager) load() {
	data, err := os.ReadFile(m.file)
	if err != nil {
		return
	}
	var list []*Workspace
	if err := json.Unmarshal(data, &list); err != nil {
		return
	}
	for _, w := range list {
		m.items[w.ID] = w
		id := 0
		fmt.Sscanf(w.ID, "ws-%d", &id)
		if id >= m.nextID {
			m.nextID = id + 1
		}
	}
}

func (m *Manager) save() {
	list := make([]*Workspace, 0, len(m.items))
	for _, w := range m.items {
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	data, _ := json.MarshalIndent(list, "", "  ")
	_ = os.WriteFile(m.file, data, 0644)
}

func (m *Manager) Create(name, path string) *Workspace {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	w := &Workspace{
		ID:        fmt.Sprintf("ws-%d", m.nextID),
		Name:      name,
		Path:      path,
		CreatedAt: time.Now(),
	}
	m.items[w.ID] = w
	m.save()
	return w
}

func (m *Manager) List() []*Workspace {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]*Workspace, 0, len(m.items))
	for _, w := range m.items {
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	return list
}

func (m *Manager) Get(id string) *Workspace {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.items[id]
}

// Delete 删除指定工作空间（仅删除记录，不删除磁盘文件）
func (m *Manager) Delete(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.items[id]; !exists {
		log.Printf("[WsManager] WARNING 删除时未找到工作空间: id=%s", id)
		return
	}

	delete(m.items, id)
	m.save()
	log.Printf("[WsManager] ✓ 工作空间已删除并持久化: id=%s", id)
}

// BrowseDir returns subdirectories of the given path for folder picker.
func BrowseDir(dirPath string) ([]DirEntry, error) {
	if dirPath == "" {
		home, _ := os.UserHomeDir()
		dirPath = home
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, err
	}
	var result []DirEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name[0] == '.' || name == "node_modules" || name == "Library" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		result = append(result, DirEntry{
			Name:    name,
			Path:    filepath.Join(dirPath, name),
			ModTime: info.ModTime(),
		})
	}
	return result, nil
}

type DirEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	ModTime time.Time `json:"mod_time"`
}
