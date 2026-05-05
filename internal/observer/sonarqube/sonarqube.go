// Package sonarqube implements the observer interface for SonarQube.
// Polls SonarQube API for new critical/major issues and feeds them as signals.
package sonarqube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// Observer polls SonarQube for code quality issues.
type Observer struct {
	baseURL  string
	token    string
	projects []string // component keys to monitor (empty = all)
	client   *http.Client
	lastPoll time.Time
}

// New creates a SonarQube observer.
func New(baseURL, token string, projects []string) *Observer {
	return &Observer{
		baseURL:  baseURL,
		token:    token,
		projects: projects,
		client:   &http.Client{Timeout: 15 * time.Second},
		lastPoll: time.Now().Add(-1 * time.Hour), // look back 1 hour on first poll
	}
}

func (o *Observer) Name() string { return "sonarqube" }

func (o *Observer) Healthy(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", o.baseURL+"/api/system/status", nil)
	o.setAuth(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	createdAfter := o.lastPoll.Format("2006-01-02T15:04:05-0700")
	o.lastPoll = time.Now()

	for _, project := range o.projects {
		issues, err := o.fetchIssues(ctx, project, createdAfter)
		if err != nil {
			log.Printf("WARN sonarqube => %s: %v", project, err)
			continue
		}

		for _, issue := range issues {
			sev := mapSeverity(issue.Severity)
			signals = append(signals, observer.Signal{
				Source:   "sonarqube",
				Service:  project,
				Name:     issue.Rule,
				Value:    1,
				Severity: sev,
				Message:  fmt.Sprintf("[%s] %s: %s (line %d)", issue.Severity, issue.Component, issue.Message, issue.Line),
				Labels: map[string]string{
					"rule":      issue.Rule,
					"type":      issue.Type,
					"file":      issue.Component,
					"line":      fmt.Sprintf("%d", issue.Line),
					"sonar_key": issue.Key,
				},
			})
		}
	}

	if len(signals) > 0 {
		log.Printf("[neo] sonarqube: %d new issues across %d projects", len(signals), len(o.projects))
	}

	return signals, nil
}

type sonarIssue struct {
	Key       string `json:"key"`
	Rule      string `json:"rule"`
	Severity  string `json:"severity"` // BLOCKER, CRITICAL, MAJOR, MINOR, INFO
	Component string `json:"component"`
	Message   string `json:"message"`
	Line      int    `json:"line"`
	Type      string `json:"type"` // BUG, VULNERABILITY, CODE_SMELL
}

func (o *Observer) fetchIssues(ctx context.Context, project, createdAfter string) ([]sonarIssue, error) {
	params := url.Values{
		"componentKeys": {project},
		"statuses":      {"OPEN,CONFIRMED,REOPENED"},
		"severities":    {"BLOCKER,CRITICAL,MAJOR"},
		"createdAfter":  {createdAfter},
		"ps":            {"50"},
	}

	req, _ := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("%s/api/issues/search?%s", o.baseURL, params.Encode()), nil)
	o.setAuth(req)

	resp, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Issues []sonarIssue `json:"issues"`
	}
	json.Unmarshal(body, &result)
	return result.Issues, nil
}

func (o *Observer) setAuth(req *http.Request) {
	if o.token != "" {
		req.SetBasicAuth(o.token, "")
	}
}

func mapSeverity(sonarSev string) observer.Severity {
	switch sonarSev {
	case "BLOCKER", "CRITICAL":
		return observer.SeverityCritical
	case "MAJOR":
		return observer.SeverityWarn
	default:
		return observer.SeverityInfo
	}
}
