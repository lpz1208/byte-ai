package git

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreatePullRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify auth header.
		if r.Header.Get("Authorization") != "token test-token" {
			t.Errorf("expected Authorization 'token test-token', got %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Accept") != "application/vnd.github.v3+json" {
			t.Errorf("unexpected Accept header: %q", r.Header.Get("Accept"))
		}

		// Verify request body.
		var payload map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if payload["title"] != "Test PR" {
			t.Errorf("expected title 'Test PR', got %v", payload["title"])
		}

		// Return mock PR.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"number":   42,
			"title":    "Test PR",
			"body":     "PR body",
			"state":    "open",
			"html_url": "https://github.com/o/r/pull/42",
			"head":     "feature",
			"base":     "main",
		})
	}))
	defer server.Close()

	client := &GitHubClient{
		token:   "test-token",
		owner:   "o",
		repo:    "r",
		baseURL: server.URL,
	}

	pr, err := client.CreatePullRequest(context.Background(), CreatePROpts{
		Title: "Test PR",
		Body:  "PR body",
		Head:  "feature",
		Base:  "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest failed: %v", err)
	}
	if pr.Number != 42 {
		t.Errorf("expected PR number 42, got %d", pr.Number)
	}
	if pr.HTMLURL != "https://github.com/o/r/pull/42" {
		t.Errorf("unexpected html_url: %q", pr.HTMLURL)
	}
}

func TestListPullRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("expected state=open, got %q", r.URL.Query().Get("state"))
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]interface{}{
			{"number": 1, "title": "PR 1", "state": "open", "html_url": "https://github.com/o/r/pull/1"},
			{"number": 2, "title": "PR 2", "state": "open", "html_url": "https://github.com/o/r/pull/2"},
		})
	}))
	defer server.Close()

	client := &GitHubClient{
		token:   "test-token",
		owner:   "o",
		repo:    "r",
		baseURL: server.URL,
	}

	prs, err := client.ListPullRequests(context.Background(), "open")
	if err != nil {
		t.Fatalf("ListPullRequests failed: %v", err)
	}
	if len(prs) != 2 {
		t.Fatalf("expected 2 PRs, got %d", len(prs))
	}
	if prs[0].Title != "PR 1" {
		t.Errorf("expected first PR title 'PR 1', got %q", prs[0].Title)
	}
}

func TestCreateIssue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}

		var payload map[string]string
		json.NewDecoder(r.Body).Decode(&payload)
		if payload["title"] != "Bug report" {
			t.Errorf("expected title 'Bug report', got %q", payload["title"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"number":   10,
			"title":    "Bug report",
			"body":     "Something is broken",
			"state":    "open",
			"html_url": "https://github.com/o/r/issues/10",
		})
	}))
	defer server.Close()

	client := &GitHubClient{
		token:   "test-token",
		owner:   "o",
		repo:    "r",
		baseURL: server.URL,
	}

	issue, err := client.CreateIssue(context.Background(), "Bug report", "Something is broken")
	if err != nil {
		t.Fatalf("CreateIssue failed: %v", err)
	}
	if issue.Number != 10 {
		t.Errorf("expected issue number 10, got %d", issue.Number)
	}
}

func TestAddComment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedPath := "/repos/o/r/issues/5/comments"
		if r.URL.Path != expectedPath {
			t.Errorf("expected path %s, got %s", expectedPath, r.URL.Path)
		}

		var payload map[string]string
		json.NewDecoder(r.Body).Decode(&payload)
		if payload["body"] != "Nice work!" {
			t.Errorf("expected body 'Nice work!', got %q", payload["body"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id":       100,
			"body":     "Nice work!",
			"html_url": "https://github.com/o/r/issues/5#issuecomment-100",
		})
	}))
	defer server.Close()

	client := &GitHubClient{
		token:   "test-token",
		owner:   "o",
		repo:    "r",
		baseURL: server.URL,
	}

	comment, err := client.AddComment(context.Background(), 5, "Nice work!")
	if err != nil {
		t.Fatalf("AddComment failed: %v", err)
	}
	if comment.ID != 100 {
		t.Errorf("expected comment ID 100, got %d", comment.ID)
	}
}

func TestGitHubAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message": "Bad credentials"}`))
	}))
	defer server.Close()

	client := &GitHubClient{
		token:   "bad-token",
		owner:   "o",
		repo:    "r",
		baseURL: server.URL,
	}

	_, err := client.ListPullRequests(context.Background(), "open")
	if err == nil {
		t.Fatal("expected error for 401 response")
	}

	apiErr, ok := err.(*GitHubAPIError)
	if !ok {
		t.Fatalf("expected *GitHubAPIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != 401 {
		t.Errorf("expected status 401, got %d", apiErr.StatusCode)
	}
}

func TestNewGitHubClientFromRemote(t *testing.T) {
	tests := []struct {
		remoteURL string
		owner     string
		repo      string
		shouldErr bool
	}{
		{"git@github.com:foo/bar.git", "foo", "bar", false},
		{"https://github.com/foo/bar.git", "foo", "bar", false},
		{"not-a-github-url", "", "", true},
	}

	for _, tt := range tests {
		client, err := NewGitHubClientFromRemote("token", tt.remoteURL)
		if tt.shouldErr {
			if err == nil {
				t.Errorf("expected error for %q", tt.remoteURL)
			}
			continue
		}
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", tt.remoteURL, err)
		}
		if client.owner != tt.owner || client.repo != tt.repo {
			t.Errorf("NewGitHubClientFromRemote(%q) = (%q, %q), want (%q, %q)",
				tt.remoteURL, client.owner, client.repo, tt.owner, tt.repo)
		}
	}
}
