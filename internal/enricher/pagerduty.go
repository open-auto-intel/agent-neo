// PagerDuty enricher — discovers on-call schedules, escalation policies, and services.
// Creates team/oncall entities linked to services in the knowledge graph.
package enricher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// PagerDutyEnricher reads PagerDuty for on-call schedules and service ownership.
type PagerDutyEnricher struct {
	token  string
	client *http.Client
}

// NewPagerDutyEnricher creates a PagerDuty enricher.
func NewPagerDutyEnricher(token string) *PagerDutyEnricher {
	return &PagerDutyEnricher{
		token:  token,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (e *PagerDutyEnricher) Name() string           { return "pagerduty" }
func (e *PagerDutyEnricher) Interval() time.Duration { return 1 * time.Hour }

func (e *PagerDutyEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	// Get current on-calls
	oncalls, err := e.getOnCalls(ctx)
	if err == nil {
		for _, oc := range oncalls {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:   fmt.Sprintf("oncall:%s", slugify(oc.EscalationPolicy)),
				Type: "oncall",
				Name: oc.UserName,
				Source: "pagerduty",
				Team: oc.EscalationPolicy,
				Metadata: map[string]string{
					"user_email":        oc.UserEmail,
					"user_name":         oc.UserName,
					"escalation_policy": oc.EscalationPolicy,
					"schedule":          oc.Schedule,
					"level":             fmt.Sprintf("%d", oc.Level),
				},
				UpdatedAt: time.Now(),
			})
		}
	}

	// Get services
	services, err := e.getServices(ctx)
	if err == nil {
		for _, svc := range services {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:   fmt.Sprintf("pagerduty-service:%s", slugify(svc.Name)),
				Type: "alerting-service",
				Name: svc.Name,
				Source: "pagerduty",
				Metadata: map[string]string{
					"status":            svc.Status,
					"escalation_policy": svc.EscalationPolicy,
					"pagerduty_id":      svc.ID,
				},
				UpdatedAt: time.Now(),
			})
		}
	}

	// Get recent incidents (change events for correlation)
	incidents, err := e.getRecentIncidents(ctx)
	if err == nil {
		for _, inc := range incidents {
			result.Changes = append(result.Changes, correlate.ChangeEvent{
				Time:    inc.CreatedAt,
				Type:    "incident",
				Service: inc.Service,
				Source:  "pagerduty",
				Details: inc.Title,
				Actor:   inc.AssignedTo,
			})
		}
	}

	return &result, nil
}

type pdOnCall struct {
	UserName         string
	UserEmail        string
	EscalationPolicy string
	Schedule         string
	Level            int
}

type pdService struct {
	ID               string
	Name             string
	Status           string
	EscalationPolicy string
}

type pdIncident struct {
	Title      string
	Service    string
	AssignedTo string
	CreatedAt  time.Time
}

func (e *PagerDutyEnricher) getOnCalls(ctx context.Context) ([]pdOnCall, error) {
	body, err := e.apiGet(ctx, "/oncalls?limit=50")
	if err != nil {
		return nil, err
	}

	var resp struct {
		Oncalls []struct {
			User struct {
				Summary string `json:"summary"`
				Email   string `json:"email"`
			} `json:"user"`
			EscalationPolicy struct {
				Summary string `json:"summary"`
			} `json:"escalation_policy"`
			Schedule struct {
				Summary string `json:"summary"`
			} `json:"schedule"`
			EscalationLevel int `json:"escalation_level"`
		} `json:"oncalls"`
	}
	json.Unmarshal(body, &resp)

	var oncalls []pdOnCall
	for _, oc := range resp.Oncalls {
		oncalls = append(oncalls, pdOnCall{
			UserName:         oc.User.Summary,
			UserEmail:        oc.User.Email,
			EscalationPolicy: oc.EscalationPolicy.Summary,
			Schedule:         oc.Schedule.Summary,
			Level:            oc.EscalationLevel,
		})
	}
	return oncalls, nil
}

func (e *PagerDutyEnricher) getServices(ctx context.Context) ([]pdService, error) {
	body, err := e.apiGet(ctx, "/services?limit=50")
	if err != nil {
		return nil, err
	}

	var resp struct {
		Services []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
			EscalationPolicy struct {
				Summary string `json:"summary"`
			} `json:"escalation_policy"`
		} `json:"services"`
	}
	json.Unmarshal(body, &resp)

	var services []pdService
	for _, s := range resp.Services {
		services = append(services, pdService{
			ID:               s.ID,
			Name:             s.Name,
			Status:           s.Status,
			EscalationPolicy: s.EscalationPolicy.Summary,
		})
	}
	return services, nil
}

func (e *PagerDutyEnricher) getRecentIncidents(ctx context.Context) ([]pdIncident, error) {
	since := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	body, err := e.apiGet(ctx, fmt.Sprintf("/incidents?since=%s&limit=20&statuses[]=resolved", since))
	if err != nil {
		return nil, err
	}

	var resp struct {
		Incidents []struct {
			Title   string `json:"title"`
			Service struct {
				Summary string `json:"summary"`
			} `json:"service"`
			Assignments []struct {
				Assignee struct {
					Summary string `json:"summary"`
				} `json:"assignee"`
			} `json:"assignments"`
			CreatedAt time.Time `json:"created_at"`
		} `json:"incidents"`
	}
	json.Unmarshal(body, &resp)

	var incidents []pdIncident
	for _, inc := range resp.Incidents {
		assignee := ""
		if len(inc.Assignments) > 0 {
			assignee = inc.Assignments[0].Assignee.Summary
		}
		incidents = append(incidents, pdIncident{
			Title:      inc.Title,
			Service:    inc.Service.Summary,
			AssignedTo: assignee,
			CreatedAt:  inc.CreatedAt,
		})
	}
	return incidents, nil
}

func (e *PagerDutyEnricher) apiGet(ctx context.Context, path string) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.pagerduty.com"+path, nil)
	req.Header.Set("Authorization", "Token token="+e.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

var _ = strings.Contains // ensure import
