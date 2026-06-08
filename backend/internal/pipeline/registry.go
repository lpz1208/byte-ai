package pipeline

import (
	"sort"
	"sync"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/llm"
	"github.com/super-individual/backend/internal/skill"
	"github.com/super-individual/backend/internal/workspace"
)

// StageDeps bundles runtime dependencies needed to create a Stage.
type StageDeps struct {
	LLM   *llm.Client
	WS    *workspace.Workspace
	Cfg   *config.Config
	Skill *skill.Skill
}

// StageFactory creates a Stage given runtime dependencies.
type StageFactory func(deps StageDeps) Stage

var (
	registryMu sync.RWMutex
	factories  = make(map[string]StageFactory)
)

// RegisterStage adds a stage factory to the global registry.
// Called from init() in each stage file.
func RegisterStage(name string, factory StageFactory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	factories[name] = factory
}

// CreateStage looks up a registered factory and creates a Stage.
func CreateStage(name string, deps StageDeps) (Stage, bool) {
	registryMu.RLock()
	factory, ok := factories[name]
	registryMu.RUnlock()
	if !ok {
		return nil, false
	}
	return factory(deps), true
}

// RegisteredStageNames returns all registered stage names (unordered).
func RegisteredStageNames() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(factories))
	for name := range factories {
		names = append(names, name)
	}
	return names
}

// RegisteredStageNamesSorted returns all registered stage names sorted
// by the order defined in the skill registry. Stages without skill metadata
// are appended at the end in alphabetical order.
func RegisteredStageNamesSorted(skills *skill.Registry) []string {
	registryMu.RLock()
	defer registryMu.RUnlock()

	// If we have skill ordering, use it.
	if skills != nil {
		ordered := skills.OrderedStageNames()
		if len(ordered) > 0 {
			// Add any registered stages not in the skill registry.
			seen := make(map[string]bool, len(ordered))
			for _, n := range ordered {
				seen[n] = true
			}
			var extra []string
			for name := range factories {
				if !seen[name] {
					extra = append(extra, name)
				}
			}
			sort.Strings(extra)
			return append(ordered, extra...)
		}
	}

	// Fallback: alphabetical.
	names := make([]string, 0, len(factories))
	for name := range factories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
