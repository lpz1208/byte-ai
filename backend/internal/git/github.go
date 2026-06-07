package git

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// GitHubClient wraps the GitHub REST API v3.
type GitHubClient struct {
	token   string
	owner   string
	repo    string
	baseURL string // defaults to https://api.github.com
}

// NewGitHubClient creates a GitHub API client.
func NewGitHubClient(token, owner, repo string) *GitHubClient {
	return &GitHubClient{
		token:   token,
		owner:   owner,
		repo:    repo,
		baseURL: "https://api.github.com",
	}
}

// NewGitHubClientFromRemote parses owner/repo from a remote URL.
func NewGitHubClientFromRemote(token, remoteURL string) (*GitHubClient, error) {
	owner, repo := ParseRemoteURL(remoteURL)
	if owner == "" || repo == "" {
		return nil, fmt.Errorf("cannot parse GitHub owner/repo from %q", remoteURL)
	}
	return NewGitHubClient(token, owner, repo), nil
}

// ParseRemoteURL extracts owner and repo from GitHub remote URLs.
// Supports SSH (git@github.com:owner/repo.git) and HTTPS formats.
func ParseRemoteURL(rawURL string) (owner, repo string) {
	// SSH: git@github.com:owner/repo.git
	sshRe := regexp.MustCompile(`git@github\.com:([^/]+)/([^/]+?)(?:\.git)?$`)
	if m := sshRe.FindStringSubmatch(rawURL); len(m) == 3 {
		return m[1], m[2]
	}
	// HTTPS: https://github.com/owner/repo.git
	httpsRe := regexp.MustCompile(`https?://github\.com/([^/]+)/([^/]+?)(?:\.git)?$`)
	if m := httpsRe.FindStringSubmatch(rawURL); len(m) == 3 {
		return m[1], m[2]
	}
	return "", ""
}

// Owner returns the repository owner.
func (g *GitHubClient) Owner() string { return g.owner }

// Repo returns the repository name.
func (g *GitHubClient) Repo() string { return g.repo }

// ---------------------------------------------------------------------------
// Pull Requests
// ---------------------------------------------------------------------------

// CreatePullRequest creates a pull request.
func (g *GitHubClient) CreatePullRequest(ctx context.Context, opts CreatePROpts) (*GitHubPR, error) {
	payload := map[string]interface{}{
		"title": opts.Title,
		"body":  opts.Body,
		"head":  opts.Head,
		"base":  opts.Base,
	}
	if opts.Draft {
		payload["draft"] = true
	}

	body, err := g.doRequest(ctx, "POST", "/pulls", payload)
	if err != nil {
		return nil, err
	}

	var pr GitHubPR
	if err := json.Unmarshal(body, &pr); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse PR response", URL: "/pulls"}
	}
	return &pr, nil
}

// ListPullRequests lists pull requests.
func (g *GitHubClient) ListPullRequests(ctx context.Context, state string) ([]GitHubPR, error) {
	path := "/pulls"
	if state != "" {
		path += "?state=" + state
	}

	body, err := g.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}

	var prs []GitHubPR
	if err := json.Unmarshal(body, &prs); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse PR list response", URL: path}
	}
	return prs, nil
}

// GetPullRequest fetches a single pull request.
func (g *GitHubClient) GetPullRequest(ctx context.Context, number int) (*GitHubPR, error) {
	path := fmt.Sprintf("/pulls/%d", number)
	body, err := g.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}

	var pr GitHubPR
	if err := json.Unmarshal(body, &pr); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse PR response", URL: path}
	}
	return &pr, nil
}

// ---------------------------------------------------------------------------
// Issues
// ---------------------------------------------------------------------------

// CreateIssue creates an issue.
func (g *GitHubClient) CreateIssue(ctx context.Context, title, body string) (*GitHubIssue, error) {
	payload := map[string]string{
		"title": title,
		"body":  body,
	}

	respBody, err := g.doRequest(ctx, "POST", "/issues", payload)
	if err != nil {
		return nil, err
	}

	var issue GitHubIssue
	if err := json.Unmarshal(respBody, &issue); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse issue response", URL: "/issues"}
	}
	return &issue, nil
}

// ListIssues lists issues.
func (g *GitHubClient) ListIssues(ctx context.Context, state string) ([]GitHubIssue, error) {
	path := "/issues"
	if state != "" {
		path += "?state=" + state
	}

	body, err := g.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}

	var issues []GitHubIssue
	if err := json.Unmarshal(body, &issues); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse issues response", URL: path}
	}
	return issues, nil
}

// ---------------------------------------------------------------------------
// Comments
// ---------------------------------------------------------------------------

// AddComment adds a comment to a PR or issue.
func (g *GitHubClient) AddComment(ctx context.Context, number int, body string) (*GitHubComment, error) {
	path := fmt.Sprintf("/issues/%d/comments", number)
	payload := map[string]string{
		"body": body,
	}

	respBody, err := g.doRequest(ctx, "POST", path, payload)
	if err != nil {
		return nil, err
	}

	var comment GitHubComment
	if err := json.Unmarshal(respBody, &comment); err != nil {
		return nil, &GitHubAPIError{StatusCode: 0, Message: "failed to parse comment response", URL: path}
	}
	return &comment, nil
}

// ---------------------------------------------------------------------------
// Internal HTTP helpers
// ---------------------------------------------------------------------------

// doRequest sends a request to the GitHub API.
func (g *GitHubClient) doRequest(ctx context.Context, method, path string, payload interface{}) ([]byte, error) {
	url := g.baseURL + "/repos/" + g.owner + "/" + g.repo + path

	var bodyReader io.Reader
	if payload != nil {
		jsonBody, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		bodyReader = bytes.NewReader(jsonBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+g.token)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode >= 300 {
		return nil, &GitHubAPIError{
			StatusCode: resp.StatusCode,
			Message:    string(respBody),
			URL:        url,
		}
	}

	return respBody, nil
}

// ---------------------------------------------------------------------------
// Utility: extract remote URL from text (e.g., user input)
// ---------------------------------------------------------------------------

// ExtractRemoteURL finds a GitHub remote URL in freeform text.
func ExtractRemoteURL(text string) string {
	re := regexp.MustCompile(
		`(?:https://github\.com/[^\s]+?\.git|https://github\.com/[^\s]+|git@github\.com:[^\s]+?\.git|git@github\.com:[^\s]+)`,
	)
	if m := re.FindString(text); m != "" {
		return strings.TrimRight(m, "。.,，")
	}
	return ""
}
