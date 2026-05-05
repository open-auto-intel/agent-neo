// Package gitlab implements the observer interface for GitLab issue polling.
// Watches for issues labeled "neo-agent" to pick up manually created tasks.
package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Observer polls GitLab for issues assigned to neo-agent.
type Observer struct {
	baseURL   string
	token     string
	projectID int
	client    *http.Client
}

// New creates a GitLab issue observer.
func New(baseURL, token string, projectID int) *Observer {
	return &Observer{
		baseURL:   baseURL,
		token:     token,
		projectID: projectID,
		client:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (o *Observer) Name() string { return "gitlab" }

func (o *Observer) Healthy(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", o.baseURL+"/api/v4/version", nil)
	req.Header.Set("PRIVATE-TOKEN", o.token)
	resp, err := o.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// Observe checks for open issues with "neo-agent" label that need attention.
func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	url := fmt.Sprintf("%s/api/v4/projects/%d/issues?labels=neo-agent&state=opened&per_page=20",
		o.baseURL, o.projectID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", o.token)

	resp, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlab issues: HTTP %d", resp.StatusCode)
	}

	var issues []gitlabIssue
	json.Unmarshal(body, &issues)

	var signals []observer.Signal
	for _, issue := range issues {
		// Only surface issues that neo-agent hasn't already processed
		// (i.e., issues created by humans, not by neo-agent itself)
		if !hasLabel(issue.Labels, "auto-fix") && !hasLabel(issue.Labels, "verified") {
			signals = append(signals, observer.Signal{
				Source:   "gitlab",
				Service:  extractServiceLabel(issue.Labels),
				Name:     fmt.Sprintf("issue_%d", issue.IID),
				Value:    float64(issue.IID),
				Message:  issue.Title,
				Severity: extractSeverity(issue.Labels),
				Labels:   map[string]string{"iid": fmt.Sprintf("%d", issue.IID), "url": issue.WebURL},
			})
		}
	}

	return signals, nil
}

type gitlabIssue struct {
	IID    int      `json:"iid"`
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
	WebURL string   `json:"web_url"`
	State  string   `json:"state"`
}

func hasLabel(labels []string, target string) bool {
	for _, l := range labels {
		if l == target {
			return true
		}
	}
	return false
}

func extractServiceLabel(labels []string) string {
	// Service names are extracted from issue labels — any label that matches
	// a known service pattern is treated as the service name. Since we can't
	// hardcode service names, we return the first non-meta label.
	metaLabels := map[string]bool{"neo-agent": true, "bug": true, "enhancement": true, "question": true}
	services := []string{} // populated dynamically below
	for _, l := range labels {
		if !metaLabels[l] {
			services = append(services, l)
		}
	}
	for _, l := range labels {
		for _, s := range services {
			if l == s {
				return s
			}
		}
	}
	return "unknown"
}

func extractSeverity(labels []string) observer.Severity {
	for _, l := range labels {
		switch l {
		case "P0", "P1":
			return observer.SeverityCritical
		case "P2", "P3":
			return observer.SeverityWarn
		}
	}
	return observer.SeverityInfo
}
