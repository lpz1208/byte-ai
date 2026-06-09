package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/pipeline"
	"github.com/super-individual/backend/internal/sandbox"
	"github.com/super-individual/backend/internal/workspace"
)

func TestBuildStageDataKeepsTestPassedBoolAndAddsCounts(t *testing.T) {
	data := buildStageData(map[string]*pipeline.StageOutput{
		"test": {
			Data: map[string]interface{}{
				"test_passed": true,
				"test_status": "passed",
			},
			TestResults: &pipeline.TestResults{
				Total:  3,
				Passed: 3,
				Failed: 0,
			},
		},
	})

	if got, ok := data["test_passed"].(bool); !ok || !got {
		t.Fatalf("test_passed = %#v, want bool true", data["test_passed"])
	}
	if got := data["test_passed_count"]; got != 3 {
		t.Fatalf("test_passed_count = %#v, want 3", got)
	}
	if got := data["test_failed_count"]; got != 0 {
		t.Fatalf("test_failed_count = %#v, want 0", got)
	}
}

func TestBuildStageDataMergesInStageOrder(t *testing.T) {
	data := buildStageData(map[string]*pipeline.StageOutput{
		"plan": {
			Data: map[string]interface{}{
				"file_paths": []string{"backend/models/article.js"},
			},
		},
		"locate": {
			Data: map[string]interface{}{
				"file_paths": []string{"frontend/src/routes/Article/Article.jsx"},
			},
		},
		"develop": {
			Data: map[string]interface{}{
				"success_files": []string{"frontend/src/routes/Article/Article.jsx"},
			},
		},
	})

	if got := pipeline.ExtractStringSlice(data, "file_paths"); len(got) != 1 || got[0] != "frontend/src/routes/Article/Article.jsx" {
		t.Fatalf("file_paths = %v, want locate output", got)
	}
	if got := pipeline.ExtractStringSlice(data, "success_files"); len(got) != 1 || got[0] != "frontend/src/routes/Article/Article.jsx" {
		t.Fatalf("success_files = %v, want develop output", got)
	}
}

func TestResumeDeployApprovalKeepsExistingOutput(t *testing.T) {
	store := newMemoryStore()
	state := pipeline.NewPipelineState("ship it", "")
	state.Status = pipeline.StatusPaused
	state.CurrentStage = "deploy"
	state.ActiveStages = []string{"deploy"}
	state.HumanInputs["deploy"] = "approved"
	state.StageOutputs["deploy"] = &pipeline.StageOutput{
		Result: "ready",
		Data: map[string]interface{}{
			"deploy_ready": false,
		},
	}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}

	orch := &Orchestrator{
		store:   store,
		cfg:     config.Default(),
		stages:  map[string]pipeline.Stage{},
		running: map[string]context.CancelFunc{},
		subs:    map[string]map[chan PipelineEvent]struct{}{},
	}
	orch.cfg.Pipeline.EnableIntervention = false

	if err := orch.Resume(context.Background(), state.ID); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		got, err := store.Load(state.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := got.StageOutputs["deploy"]; !ok {
			t.Fatal("deploy output was deleted on approval resume")
		}
		if got.Status != pipeline.StatusRunning || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSyncFilesToWorkspaceIgnoresGenerateOnlyPaths(t *testing.T) {
	targetDir := t.TempDir()
	path := filepath.Join(targetDir, "frontend", "src", "routes", "Article", "Article.jsx")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sandboxMgr, err := sandbox.New(targetDir, filepath.Join(t.TempDir(), "sandboxes"))
	if err != nil {
		t.Fatal(err)
	}
	state := pipeline.NewPipelineState("change article", "")
	if _, err := sandboxMgr.CreateFrom(state.ID, targetDir); err != nil {
		t.Fatal(err)
	}
	sandboxWS, err := sandboxMgr.Get(state.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sandboxWS.WriteFile("frontend/src/routes/Article/Article.jsx", []byte("sandbox generated\n")); err != nil {
		t.Fatal(err)
	}
	targetWS, err := workspace.New(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	orch := &Orchestrator{
		ws:         targetWS,
		sandboxMgr: sandboxMgr,
	}
	state.StageOutputs["generate"] = &pipeline.StageOutput{
		FilesModified: []string{"frontend/src/routes/Article/Article.jsx"},
	}

	if err := orch.syncFilesToWorkspace(state); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "target\n" {
		t.Fatalf("generate-only path was synced to target: %q", content)
	}
}

func TestSyncFilesToWorkspaceCopiesDevelopFiles(t *testing.T) {
	targetDir := t.TempDir()
	path := filepath.Join(targetDir, "frontend", "src", "routes", "Article", "Article.jsx")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sandboxMgr, err := sandbox.New(targetDir, filepath.Join(t.TempDir(), "sandboxes"))
	if err != nil {
		t.Fatal(err)
	}
	state := pipeline.NewPipelineState("change article", "")
	if _, err := sandboxMgr.CreateFrom(state.ID, targetDir); err != nil {
		t.Fatal(err)
	}
	sandboxWS, err := sandboxMgr.Get(state.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sandboxWS.WriteFile("frontend/src/routes/Article/Article.jsx", []byte("sandbox developed\n")); err != nil {
		t.Fatal(err)
	}
	targetWS, err := workspace.New(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	orch := &Orchestrator{
		ws:         targetWS,
		sandboxMgr: sandboxMgr,
	}
	state.StageOutputs["develop"] = &pipeline.StageOutput{
		FilesModified: []string{"frontend/src/routes/Article/Article.jsx"},
	}

	if err := orch.syncFilesToWorkspace(state); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "sandbox developed\n" {
		t.Fatalf("develop path was not synced to target: %q", content)
	}
}

type memoryStore struct {
	state *pipeline.PipelineState
}

func newMemoryStore() *memoryStore {
	return &memoryStore{}
}

func (s *memoryStore) Save(state *pipeline.PipelineState) error {
	s.state = state
	return nil
}

func (s *memoryStore) Load(id string) (*pipeline.PipelineState, error) {
	return s.state, nil
}

func (s *memoryStore) List() ([]*pipeline.PipelineState, error) {
	if s.state == nil {
		return nil, nil
	}
	return []*pipeline.PipelineState{s.state}, nil
}

func (s *memoryStore) Delete(id string) error {
	s.state = nil
	return nil
}
