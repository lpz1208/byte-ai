package git

import (
	"context"
	"fmt"
	"strings"
)

// ---------------------------------------------------------------------------
// Remote management
// ---------------------------------------------------------------------------

// ListRemotes returns all configured remotes.
func (c *Client) ListRemotes(ctx context.Context) ([]RemoteInfo, error) {
	out, err := c.runCombined(ctx, "remote", "-v")
	if err != nil {
		return nil, err
	}

	var remotes []RemoteInfo
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Format: "origin	https://github.com/o/r.git (fetch)"
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		name := parts[0]
		rest := parts[1]
		rType := "fetch"
		if strings.HasSuffix(rest, "(push)") {
			rType = "push"
		}
		// Extract URL by trimming " (fetch)" or " (push)".
		url := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(rest, "(fetch)"), "(push)"))

		remotes = append(remotes, RemoteInfo{
			Name: name,
			URL:  url,
			Type: rType,
		})
	}
	return remotes, nil
}

// GetRemoteURL returns the URL of a named remote.
func (c *Client) GetRemoteURL(ctx context.Context, name string) (string, error) {
	if name == "" {
		name = "origin"
	}
	out, err := c.runCombined(ctx, "remote", "get-url", name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// AddRemote adds a new remote.
func (c *Client) AddRemote(ctx context.Context, name, url string) error {
	_, _, err := c.run(ctx, "remote", "add", name, url)
	return err
}

// SetRemoteURL changes the URL of an existing remote.
func (c *Client) SetRemoteURL(ctx context.Context, name, url string) error {
	_, _, err := c.run(ctx, "remote", "set-url", name, url)
	return err
}

// RemoveRemote deletes a remote.
func (c *Client) RemoveRemote(ctx context.Context, name string) error {
	_, _, err := c.run(ctx, "remote", "remove", name)
	return err
}

// ---------------------------------------------------------------------------
// Merge
// ---------------------------------------------------------------------------

// Merge merges a branch into the current branch.
func (c *Client) Merge(ctx context.Context, branch string, noFF bool) (*MergeResult, error) {
	args := []string{"merge"}
	if noFF {
		args = append(args, "--no-ff")
	}
	args = append(args, branch)

	out, err := c.runCombined(ctx, args...)
	result := &MergeResult{Output: out}

	if err != nil {
		// Check for conflicts.
		if strings.Contains(out, "CONFLICT") {
			conflicts := c.extractConflicts(out)
			result.Conflicts = conflicts
			return result, &MergeConflictError{
				Conflicts: conflicts,
				Output:    out,
			}
		}
		return result, err
	}

	result.Success = true
	result.FastForward = strings.Contains(out, "Fast-forward")

	// Try to get merge commit SHA.
	if sha, err := c.CurrentSHA(ctx); err == nil {
		result.SHA = sha
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// Rebase
// ---------------------------------------------------------------------------

// Rebase rebases the current branch onto the given base.
func (c *Client) Rebase(ctx context.Context, onto string) (*RebaseResult, error) {
	out, err := c.runCombined(ctx, "rebase", onto)
	result := &RebaseResult{Output: out}

	if err != nil {
		if strings.Contains(out, "CONFLICT") {
			conflicts := c.extractConflicts(out)
			result.Conflicts = conflicts
			return result, &MergeConflictError{
				Conflicts: conflicts,
				Output:    out,
			}
		}
		return result, err
	}

	result.Success = true
	return result, nil
}

// RebaseAbort aborts an in-progress rebase.
func (c *Client) RebaseAbort(ctx context.Context) error {
	_, _, err := c.run(ctx, "rebase", "--abort")
	return err
}

// RebaseContinue continues an in-progress rebase after conflict resolution.
func (c *Client) RebaseContinue(ctx context.Context) error {
	_, _, err := c.run(ctx, "rebase", "--continue")
	return err
}

// ---------------------------------------------------------------------------
// Stash
// ---------------------------------------------------------------------------

// StashPush saves local modifications to a new stash.
func (c *Client) StashPush(ctx context.Context, message string, includeUntracked bool) error {
	args := []string{"stash", "push"}
	if includeUntracked {
		args = append(args, "-u")
	}
	if message != "" {
		args = append(args, "-m", message)
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// StashPop applies and removes the most recent stash (or a specific index).
func (c *Client) StashPop(ctx context.Context, index int) error {
	args := []string{"stash", "pop"}
	if index > 0 {
		args = append(args, fmt.Sprintf("stash@{%d}", index))
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// StashApply applies a stash without removing it.
func (c *Client) StashApply(ctx context.Context, index int) error {
	args := []string{"stash", "apply"}
	if index > 0 {
		args = append(args, "stash@{"+string(rune('0'+index))+"}")
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// StashList returns all stash entries.
func (c *Client) StashList(ctx context.Context) ([]StashEntry, error) {
	out, err := c.runCombined(ctx, "stash", "list")
	if err != nil {
		return nil, err
	}

	var entries []StashEntry
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Format: stash@{0}: On main: work in progress
		colonIdx := strings.Index(line, ":")
		if colonIdx < 0 {
			continue
		}
		indexPart := line[:colonIdx]
		// Parse index.
		idx := 0
		if braceStart := strings.Index(indexPart, "{"); braceStart >= 0 {
			if braceEnd := strings.Index(indexPart, "}"); braceEnd > braceStart {
				numStr := indexPart[braceStart+1 : braceEnd]
				for _, ch := range numStr {
					if ch >= '0' && ch <= '9' {
						idx = idx*10 + int(ch-'0')
					}
				}
			}
		}

		rest := strings.TrimSpace(line[colonIdx+1:])
		// Parse branch: "On main: work in progress"
		branch := ""
		message := rest
		if strings.HasPrefix(rest, "On ") {
			if colonIdx2 := strings.Index(rest, ":"); colonIdx2 >= 0 {
				branch = strings.TrimSpace(rest[3:colonIdx2])
				message = strings.TrimSpace(rest[colonIdx2+1:])
			}
		}

		entries = append(entries, StashEntry{
			Index:   idx,
			Message: message,
			Branch:  branch,
		})
	}
	return entries, nil
}

// StashDrop removes a stash entry.
func (c *Client) StashDrop(ctx context.Context, index int) error {
	args := []string{"stash", "drop"}
	if index > 0 {
		args = append(args, "stash@{"+string(rune('0'+index))+"}")
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// ---------------------------------------------------------------------------
// Fetch
// ---------------------------------------------------------------------------

// Fetch downloads objects and refs from a remote without merging.
func (c *Client) Fetch(ctx context.Context, remote string, prune bool) error {
	if remote == "" {
		remote = "origin"
	}
	args := []string{"fetch", remote}
	if prune {
		args = append(args, "--prune")
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// ---------------------------------------------------------------------------
// Tag
// ---------------------------------------------------------------------------

// ListTags returns all tags.
func (c *Client) ListTags(ctx context.Context) ([]TagInfo, error) {
	out, err := c.runCombined(ctx, "tag", "-l")
	if err != nil {
		return nil, err
	}

	var tags []TagInfo
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		tags = append(tags, TagInfo{Name: name})
	}

	// Enrich with target SHAs.
	for i := range tags {
		if sha, err := c.runCombined(ctx, "rev-list", "-1", tags[i].Name); err == nil {
			tags[i].Target = strings.TrimSpace(sha)
		}
	}

	return tags, nil
}

// CreateTag creates a new tag.
// If message is non-empty, creates an annotated tag. ref is the commit to tag.
func (c *Client) CreateTag(ctx context.Context, name, message, ref string) error {
	args := []string{"tag"}
	if message != "" {
		args = append(args, "-a", name, "-m", message)
	} else {
		args = append(args, name)
	}
	if ref != "" {
		args = append(args, ref)
	}
	_, _, err := c.run(ctx, args...)
	return err
}

// DeleteTag deletes a tag.
func (c *Client) DeleteTag(ctx context.Context, name string) error {
	_, _, err := c.run(ctx, "tag", "-d", name)
	return err
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// extractConflicts parses conflict file paths from git merge/rebase output.
func (c *Client) extractConflicts(output string) []string {
	var conflicts []string
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CONFLICT (") {
			// Extract path from: CONFLICT (content): Merge conflict in path/to/file
			if idx := strings.LastIndex(line, " in "); idx >= 0 {
				conflicts = append(conflicts, line[idx+4:])
			}
			// CONFLICT (modify/delete): ... deleted in ... and ... in path
			if idx := strings.LastIndex(line, " in "); idx >= 0 && !strings.Contains(line, "Merge conflict") {
				conflicts = append(conflicts, line[idx+4:])
			}
		}
	}
	return conflicts
}
