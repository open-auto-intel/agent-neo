// Confluence enricher — discovers runbooks, architecture docs, and tribal knowledge.
// Creates runbook entities linked to services in the knowledge graph.
package enricher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// ConfluenceEnricher reads Confluence for runbooks and architecture docs.
type ConfluenceEnricher struct {
	baseURL string
	token   string
	spaces  []string // space keys to scan (empty = all)
	client  *http.Client
}

// NewConfluenceEnricher creates a Confluence enricher.
func NewConfluenceEnricher(baseURL, token string, spaces []string) *ConfluenceEnricher {
	return &ConfluenceEnricher{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		token:   token,
		spaces:  spaces,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (e *ConfluenceEnricher) Name() string           { return "confluence" }
func (e *ConfluenceEnricher) Interval() time.Duration { return 24 * time.Hour }

func (e *ConfluenceEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	// Search for runbook pages
	runbooks, err := e.searchPages(ctx, "label = runbook OR label = runbooks OR label = playbook OR title ~ runbook")
	if err == nil {
		for _, page := range runbooks {
			service := extractServiceFromTitle(page.Title)
			entity := correlate.Entity{
				ID:     fmt.Sprintf("runbook:%s", slugify(page.Title)),
				Type:   "runbook",
				Name:   page.Title,
				Source: "confluence",
				Metadata: map[string]string{
					"url":          fmt.Sprintf("%s%s", e.baseURL, page.Links.WebUI),
					"space":        page.Space.Key,
					"last_updated": page.Version.When,
					"service":      service,
				},
				UpdatedAt: time.Now(),
			}
			if service != "" {
				entity.Dependencies = []string{"service:" + service}
			}
			result.Entities = append(result.Entities, entity)
		}
	}

	// Search for architecture docs
	archDocs, err := e.searchPages(ctx, "label = architecture OR label = design-doc OR title ~ architecture")
	if err == nil {
		for _, page := range archDocs {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:     fmt.Sprintf("doc:%s", slugify(page.Title)),
				Type:   "documentation",
				Name:   page.Title,
				Source: "confluence",
				Metadata: map[string]string{
					"url":          fmt.Sprintf("%s%s", e.baseURL, page.Links.WebUI),
					"space":        page.Space.Key,
					"last_updated": page.Version.When,
					"doc_type":     "architecture",
				},
				UpdatedAt: time.Now(),
			})
		}
	}

	// Search for incident post-mortems (historical knowledge)
	postmortems, err := e.searchPages(ctx, "label = postmortem OR label = post-mortem OR label = incident-report")
	if err == nil {
		for _, page := range postmortems {
			result.Entities = append(result.Entities, correlate.Entity{
				ID:     fmt.Sprintf("postmortem:%s", slugify(page.Title)),
				Type:   "postmortem",
				Name:   page.Title,
				Source: "confluence",
				Metadata: map[string]string{
					"url":          fmt.Sprintf("%s%s", e.baseURL, page.Links.WebUI),
					"space":        page.Space.Key,
					"last_updated": page.Version.When,
				},
				UpdatedAt: time.Now(),
			})
		}
	}

	return &result, nil
}

type confluencePage struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Space   struct {
		Key string `json:"key"`
	} `json:"space"`
	Version struct {
		When string `json:"when"`
	} `json:"version"`
	Links struct {
		WebUI string `json:"webui"`
	} `json:"_links"`
}

func (e *ConfluenceEnricher) searchPages(ctx context.Context, cql string) ([]confluencePage, error) {
	u := fmt.Sprintf("%s/rest/api/content/search?cql=%s&limit=50&expand=version,space",
		e.baseURL, url.QueryEscape(cql))

	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Results []confluencePage `json:"results"`
	}
	json.Unmarshal(body, &result)
	return result.Results, nil
}

func extractServiceFromTitle(title string) string {
	// Common patterns: "API Gateway Runbook", "billing-service: Incident Playbook"
	lower := strings.ToLower(title)
	// Strip common suffixes
	for _, suffix := range []string{" runbook", " playbook", " guide", " sop", " procedure", " incident"} {
		lower = strings.TrimSuffix(lower, suffix)
	}
	// If it looks like a service name (has hyphens or underscores), use it
	parts := strings.Fields(lower)
	if len(parts) > 0 {
		candidate := parts[0]
		if strings.Contains(candidate, "-") || strings.Contains(candidate, "_") {
			return candidate
		}
	}
	return ""
}

func slugify(s string) string {
	s = strings.ToLower(s)
	s = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		if r == ' ' || r == '_' {
			return '-'
		}
		return -1
	}, s)
	return s
}
