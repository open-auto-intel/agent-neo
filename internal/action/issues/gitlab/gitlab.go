// Package gitlab implements the IssueTracker interface via GitLab API v4.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// IssueTracker manages GitLab issues and merge requests.
type IssueTracker struct {
	baseURL         string
	token           string
	triggerToken    string         // pipeline trigger token for CI/CD
	defaultProject  int            // fallback project ID
	serviceProjects map[string]int // service name → project ID
	client          *http.Client
}

// New creates a GitLab issue tracker.
func New(baseURL, token string, defaultProject int, serviceProjects map[string]int, triggerToken string) *IssueTracker {
	if serviceProjects == nil {
		serviceProjects = make(map[string]int)
	}
	return &IssueTracker{
		baseURL:         strings.TrimRight(baseURL, "/"),
		token:           token,
		triggerToken:    triggerToken,
		defaultProject:  defaultProject,
		serviceProjects: serviceProjects,
		client:          &http.Client{Timeout: 15 * time.Second},
	}
}

// projectForService returns the GitLab project ID for filing issues about a service.
func (g *IssueTracker) projectForService(service string) int {
	if pid, ok := g.serviceProjects[service]; ok {
		return pid
	}
	return g.defaultProject
}

// CreateIssue creates a new GitLab issue on the appropriate project for the service.
// The service name is extracted from labels (first label matching a known service).
func (g *IssueTracker) CreateIssue(ctx context.Context, title, body string, labels []string, severity string) (int, string, error) {
	// Route to service-specific project
	service := ""
	for _, l := range labels {
		if _, ok := g.serviceProjects[l]; ok {
			service = l
			break
		}
	}
	pid := g.projectForService(service)

	payload := map[string]interface{}{
		"title":       title,
		"description": body,
		"labels":      strings.Join(labels, ","),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues", g.baseURL, pid)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("gitlab create issue: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 201 {
		return 0, "", fmt.Errorf("gitlab: HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return 0, "", fmt.Errorf("gitlab parse response: %w", err)
	}

	return result.IID, result.WebURL, nil
}

// CommentOnIssue adds a note to an existing issue.
func (g *IssueTracker) CommentOnIssue(ctx context.Context, issueIID int, comment string) error {
	payload := map[string]string{"body": comment}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d/notes", g.baseURL, g.defaultProject, issueIID)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab comment: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab comment: HTTP %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// CloseIssue closes an issue with a final comment.
func (g *IssueTracker) CloseIssue(ctx context.Context, issueIID int, comment string) error {
	if comment != "" {
		g.CommentOnIssue(ctx, issueIID, comment)
	}

	payload := map[string]string{"state_event": "close"}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d", g.baseURL, g.defaultProject, issueIID)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab close: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab close: HTTP %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// CreateBranch creates a new branch from master.
func (g *IssueTracker) CreateBranch(ctx context.Context, name, ref string) error {
	payload := map[string]string{
		"branch": name,
		"ref":    ref,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/repository/branches", g.baseURL, g.defaultProject)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab create branch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab create branch: HTTP %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// CreateMR creates a merge request.
func (g *IssueTracker) CreateMR(ctx context.Context, title, description, sourceBranch, targetBranch string, labels []string) (int, string, error) {
	payload := map[string]interface{}{
		"title":         title,
		"description":   description,
		"source_branch": sourceBranch,
		"target_branch": targetBranch,
		"labels":        strings.Join(labels, ","),
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests", g.baseURL, g.defaultProject)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("gitlab create MR: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		return 0, "", fmt.Errorf("gitlab create MR: HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return 0, "", err
	}

	return result.IID, result.WebURL, nil
}

// Issue represents a GitLab issue returned from search.
type Issue struct {
	IID         int      `json:"iid"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Labels      []string `json:"labels"`
	State       string   `json:"state"`
	WebURL      string   `json:"web_url"`
	CreatedAt   string   `json:"created_at"`
}

// ListOpenIssues returns open issues in the service's project filtered by neo-agent label.
func (g *IssueTracker) ListOpenIssues(ctx context.Context, service string) ([]Issue, error) {
	pid := g.projectForService(service)
	labels := "neo-agent," + service

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues?state=opened&labels=%s&per_page=50",
		g.baseURL, pid, labels)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab list issues: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab list issues: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var issues []Issue
	if err := json.Unmarshal(body, &issues); err != nil {
		return nil, fmt.Errorf("gitlab parse issues: %w", err)
	}
	return issues, nil
}

// CommentOnIssueInProject adds a note to an issue in a specific service's project.
func (g *IssueTracker) CommentOnIssueInProject(ctx context.Context, service string, issueIID int, comment string) error {
	pid := g.projectForService(service)
	payload := map[string]string{"body": comment}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d/notes", g.baseURL, pid, issueIID)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab comment: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab comment: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// Note represents a comment on a GitLab issue.
type Note struct {
	ID        int    `json:"id"`
	Body      string `json:"body"`
	Author    struct {
		Username string `json:"username"`
	} `json:"author"`
	System    bool   `json:"system"`
	CreatedAt string `json:"created_at"`
}

// GetIssueNotes returns human comments on an issue, filtering out system notes and
// notes by the given bot username. Only returns notes with ID > sinceNoteID.
func (g *IssueTracker) GetIssueNotes(ctx context.Context, projectID, issueIID int, sinceNoteID int, botUsername string) ([]Note, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d/notes?sort=asc&per_page=100",
		g.baseURL, projectID, issueIID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab get notes: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab get notes: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var allNotes []Note
	if err := json.Unmarshal(body, &allNotes); err != nil {
		return nil, fmt.Errorf("gitlab parse notes: %w", err)
	}

	// Filter: skip system notes, bot's own notes, and already-seen notes
	var filtered []Note
	for _, n := range allNotes {
		if n.System {
			continue
		}
		if n.Author.Username == botUsername {
			continue
		}
		if n.ID <= sinceNoteID {
			continue
		}
		filtered = append(filtered, n)
	}
	return filtered, nil
}

// CloseIssueInProject closes an issue in a specific service's project with a final comment.
func (g *IssueTracker) CloseIssueInProject(ctx context.Context, service string, issueIID int, comment string) error {
	pid := g.projectForService(service)
	if comment != "" {
		g.CommentOnIssueInProject(ctx, service, issueIID, comment)
	}

	payload := map[string]string{"state_event": "close"}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d", g.baseURL, pid, issueIID)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab close: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab close: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ProjectForService exposes project routing for external callers.
func (g *IssueTracker) ProjectForService(service string) int {
	return g.projectForService(service)
}

// ServiceProjects returns the service→project mapping.
func (g *IssueTracker) ServiceProjects() map[string]int {
	return g.serviceProjects
}

// DeleteBranch deletes a branch (for cleanup after merge).
func (g *IssueTracker) DeleteBranch(ctx context.Context, name string) error {
	url := fmt.Sprintf("%s/api/v4/projects/%d/repository/branches/%s", g.baseURL, g.defaultProject, name)
	req, err := http.NewRequestWithContext(ctx, "DELETE", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// --- Tier 2/3 API methods ---

// MergeRequest represents a GitLab merge request.
type MergeRequest struct {
	IID          int      `json:"iid"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Labels       []string `json:"labels"`
	State        string   `json:"state"`
	WebURL       string   `json:"web_url"`
	SourceBranch string   `json:"source_branch"`
	TargetBranch string   `json:"target_branch"`
	CreatedAt    string   `json:"created_at"`
	Author       struct {
		Username string `json:"username"`
	} `json:"author"`
}

// ListOpenIssuesByLabels returns open issues with the given labels, excluding issues
// that have any of the excludeLabels. Used by Tier 2 to find issues needing deep investigation.
func (g *IssueTracker) ListOpenIssuesByLabels(ctx context.Context, projectID int, includeLabels, excludeLabels []string) ([]Issue, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/issues?state=opened&labels=%s&per_page=50&sort=asc&order_by=created_at",
		g.baseURL, projectID, strings.Join(includeLabels, ","))

	if len(excludeLabels) > 0 {
		url += "&not[labels]=" + strings.Join(excludeLabels, ",")
	}

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab list issues by labels: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab list issues: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var issues []Issue
	if err := json.Unmarshal(body, &issues); err != nil {
		return nil, fmt.Errorf("gitlab parse issues: %w", err)
	}
	return issues, nil
}

// GetIssue returns a single issue with full description.
func (g *IssueTracker) GetIssue(ctx context.Context, projectID, issueIID int) (*Issue, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d", g.baseURL, projectID, issueIID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab get issue: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab get issue: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var issue Issue
	if err := json.Unmarshal(body, &issue); err != nil {
		return nil, fmt.Errorf("gitlab parse issue: %w", err)
	}
	return &issue, nil
}

// AddLabelToIssue adds a label to an existing issue without removing existing labels.
func (g *IssueTracker) AddLabelToIssue(ctx context.Context, projectID, issueIID int, label string) error {
	payload := map[string]string{"add_labels": label}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/issues/%d", g.baseURL, projectID, issueIID)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab add label to issue: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab add label: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// AddLabelToMR adds a label to an existing merge request.
func (g *IssueTracker) AddLabelToMR(ctx context.Context, projectID, mrIID int, label string) error {
	payload := map[string]string{"add_labels": label}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests/%d", g.baseURL, projectID, mrIID)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab add label to MR: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab add label to MR: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ListOpenMRs returns open merge requests in a project filtered by labels.
func (g *IssueTracker) ListOpenMRs(ctx context.Context, projectID int, labels string) ([]MergeRequest, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests?state=opened&labels=%s&per_page=50",
		g.baseURL, projectID, labels)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab list MRs: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab list MRs: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var mrs []MergeRequest
	if err := json.Unmarshal(body, &mrs); err != nil {
		return nil, fmt.Errorf("gitlab parse MRs: %w", err)
	}
	return mrs, nil
}

// GetMRDiff returns the diff of a merge request.
func (g *IssueTracker) GetMRDiff(ctx context.Context, projectID, mrIID int) (string, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests/%d/changes", g.baseURL, projectID, mrIID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("gitlab get MR diff: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("gitlab get MR diff: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Changes []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Diff    string `json:"diff"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("gitlab parse MR diff: %w", err)
	}

	var sb strings.Builder
	for _, c := range result.Changes {
		sb.WriteString(fmt.Sprintf("--- a/%s\n+++ b/%s\n%s\n", c.OldPath, c.NewPath, c.Diff))
	}
	return sb.String(), nil
}

// CommentOnMR adds a note to a merge request.
func (g *IssueTracker) CommentOnMR(ctx context.Context, projectID, mrIID int, comment string) error {
	payload := map[string]string{"body": comment}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests/%d/notes", g.baseURL, projectID, mrIID)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab comment on MR: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab comment on MR: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// --- Semver tagging + pipeline trigger + merge ---

// Tag represents a GitLab repository tag.
type Tag struct {
	Name   string `json:"name"`
	Commit struct {
		ID string `json:"id"` // commit SHA
	} `json:"commit"`
}

// CreateTag creates an annotated tag on a project.
func (g *IssueTracker) CreateTag(ctx context.Context, projectID int, tagName, ref, message string) error {
	payload := map[string]string{
		"tag_name": tagName,
		"ref":      ref,
		"message":  message,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/repository/tags", g.baseURL, projectID)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab create tag: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab create tag: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ListTags returns tags for a project, ordered by version descending.
func (g *IssueTracker) ListTags(ctx context.Context, projectID int) ([]Tag, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/repository/tags?order_by=version&sort=desc&per_page=20",
		g.baseURL, projectID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab list tags: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab list tags: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var tags []Tag
	if err := json.Unmarshal(body, &tags); err != nil {
		return nil, fmt.Errorf("gitlab parse tags: %w", err)
	}
	return tags, nil
}

// GetPreviousTag returns the tag before the given current tag.
func (g *IssueTracker) GetPreviousTag(ctx context.Context, projectID int, currentTag string) (string, error) {
	tags, err := g.ListTags(ctx, projectID)
	if err != nil {
		return "", err
	}

	found := false
	for _, t := range tags {
		if found {
			return t.Name, nil
		}
		if t.Name == currentTag {
			found = true
		}
	}
	return "", fmt.Errorf("no previous tag found before %s", currentTag)
}

// TriggerPipeline triggers a CI/CD pipeline via the trigger token.
func (g *IssueTracker) TriggerPipeline(ctx context.Context, projectID int, ref string, vars map[string]string) error {
	if g.triggerToken == "" {
		return fmt.Errorf("no trigger token configured")
	}

	payload := map[string]interface{}{
		"token":     g.triggerToken,
		"ref":       ref,
		"variables": vars,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/api/v4/projects/%d/trigger/pipeline", g.baseURL, projectID)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab trigger pipeline: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab trigger pipeline: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// MergeMR merges a merge request. Used by T3 auto-merge when approved.
func (g *IssueTracker) MergeMR(ctx context.Context, projectID, mrIID int) error {
	url := fmt.Sprintf("%s/api/v4/projects/%d/merge_requests/%d/merge", g.baseURL, projectID, mrIID)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab merge MR: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitlab merge MR: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
