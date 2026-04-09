// Package github implements the IssueTracker interface for GitHub.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// IssueTracker manages GitHub issues.
type IssueTracker struct {
	token  string
	owner  string
	repo   string
	client *http.Client
}

// New creates a GitHub issue tracker.
func New(token, owner, repo string) *IssueTracker {
	return &IssueTracker{
		token:  token,
		owner:  owner,
		repo:   repo,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

// CreateIssue creates a GitHub issue and returns its number and URL.
func (t *IssueTracker) CreateIssue(ctx context.Context, title, body string, labels []string, severity string) (int, string, error) {
	payload := map[string]interface{}{
		"title":  title,
		"body":   body,
		"labels": labels,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/issues", t.owner, t.repo)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	t.setAuth(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("create issue: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		return 0, "", fmt.Errorf("create issue HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	json.Unmarshal(respBody, &result)

	return result.Number, result.HTMLURL, nil
}

// CommentOnIssue adds a comment to a GitHub issue.
func (t *IssueTracker) CommentOnIssue(ctx context.Context, issueID int, comment string) error {
	payload := map[string]string{"body": comment}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/issues/%d/comments", t.owner, t.repo, issueID)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	t.setAuth(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("comment HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// CloseIssue closes a GitHub issue with an optional comment.
func (t *IssueTracker) CloseIssue(ctx context.Context, issueID int, comment string) error {
	if comment != "" {
		t.CommentOnIssue(ctx, issueID, comment)
	}

	payload := map[string]string{"state": "closed"}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/issues/%d", t.owner, t.repo, issueID)
	req, _ := http.NewRequestWithContext(ctx, "PATCH", url, bytes.NewReader(data))
	t.setAuth(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("close issue HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func (t *IssueTracker) setAuth(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
}
