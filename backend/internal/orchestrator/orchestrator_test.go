package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/pipeline"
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
