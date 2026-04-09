// Package gitlab_ci implements the Deployer interface via GitLab CI/CD pipeline triggers.
package gitlab_ci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Deployer triggers GitLab CI/CD pipelines for deployments.
type Deployer struct {
	baseURL      string
	token        string
	projectID    int
	triggerToken string
	client       *http.Client
}

// New creates a GitLab CI/CD deployer.
func New(baseURL, token string, projectID int, triggerToken string) *Deployer {
	return &Deployer{
		baseURL:      baseURL,
		token:        token,
		projectID:    projectID,
		triggerToken: triggerToken,
		client:       &http.Client{Timeout: 15 * time.Second},
	}
}

// Deploy triggers a pipeline for the given service on the given ref (branch/tag).
func (d *Deployer) Deploy(ctx context.Context, service string, ref string) (string, error) {
	if ref == "" {
		ref = "master"
	}

	payload := map[string]interface{}{
		"ref": ref,
		"variables": []map[string]string{
			{"key": "DEPLOY_SERVICE", "value": service},
		},
	}

	if d.triggerToken != "" {
		// Use pipeline trigger token (no PRIVATE-TOKEN needed)
		payload["token"] = d.triggerToken
	}

	data, _ := json.Marshal(payload)

	var url string
	if d.triggerToken != "" {
		url = fmt.Sprintf("%s/api/v4/projects/%d/trigger/pipeline", d.baseURL, d.projectID)
	} else {
		url = fmt.Sprintf("%s/api/v4/projects/%d/pipeline", d.baseURL, d.projectID)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if d.triggerToken == "" {
		req.Header.Set("PRIVATE-TOKEN", d.token)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("trigger pipeline: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		return "", fmt.Errorf("trigger pipeline: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		ID     int    `json:"id"`
		WebURL string `json:"web_url"`
	}
	json.Unmarshal(body, &result)

	return fmt.Sprintf("%d", result.ID), nil
}

// Status checks the status of a pipeline by ID.
func (d *Deployer) Status(ctx context.Context, pipelineID string) (string, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/pipelines/%s", d.baseURL, d.projectID, pipelineID)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("PRIVATE-TOKEN", d.token)

	resp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Status string `json:"status"`
	}
	json.Unmarshal(body, &result)

	return result.Status, nil
}
