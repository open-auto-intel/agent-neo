// Package dedup provides semantic deduplication using vector embeddings.
// Instead of string-matching on service/category/keywords, embed the incident
// description and compare via cosine similarity against previously filed issues.
// If cosine > threshold, it's a duplicate.
package dedup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	collection       = "neo_dedup"
	similarityThresh = 0.85 // cosine threshold — above this = duplicate
)

// SemanticDedup uses vector embeddings for incident deduplication.
type SemanticDedup struct {
	embedURL   string
	qdrantURL  string
	gitlabURL  string
	gitlabToken string
	client     *http.Client
}

// New creates a SemanticDedup instance and ensures the Qdrant collection exists.
func New(embedURL, qdrantURL, gitlabURL, gitlabToken string) *SemanticDedup {
	sd := &SemanticDedup{
		embedURL:    embedURL,
		qdrantURL:   qdrantURL,
		gitlabURL:   gitlabURL,
		gitlabToken: gitlabToken,
		client:      &http.Client{Timeout: 10 * time.Second},
	}
	sd.ensureCollection()
	return sd
}

// IsDuplicate checks if an incident is semantically similar to any open issue.
// Returns (isDuplicate, matchedIssueIID, similarity score).
func (sd *SemanticDedup) IsDuplicate(ctx context.Context, service, signalName, rootCause string) (bool, int, float64) {
	// Build dedup text: service + signal name + root cause summary
	dedupText := fmt.Sprintf("service:%s signal:%s %s", service, signalName, rootCause)

	vec, err := sd.embed(ctx, dedupText)
	if err != nil {
		log.Printf("WARN dedup => embed: %v", err)
		return false, 0, 0
	}

	// Search for similar open issues
	match, issueIID, score := sd.searchSimilar(ctx, vec)
	if match {
		log.Printf("[neo] dedup: semantic match (score=%.3f) for %s/%s → issue #%d", score, service, signalName, issueIID)
	}
	return match, issueIID, score
}

// RecordIssue stores an incident's embedding after filing so future duplicates can be caught.
func (sd *SemanticDedup) RecordIssue(ctx context.Context, service, signalName, rootCause string, gitlabIssueIID int) {
	dedupText := fmt.Sprintf("service:%s signal:%s %s", service, signalName, rootCause)

	vec, err := sd.embed(ctx, dedupText)
	if err != nil {
		log.Printf("WARN dedup => embed for record: %v", err)
		return
	}

	sd.upsertPoint(ctx, vec, service, signalName, rootCause, gitlabIssueIID)
}

// CloseIssue marks an issue as closed in the dedup store so it no longer blocks new filings.
func (sd *SemanticDedup) CloseIssue(ctx context.Context, gitlabIssueIID int) {
	// Delete points with this issue IID
	payload := map[string]interface{}{
		"filter": map[string]interface{}{
			"must": []map[string]interface{}{
				{"key": "issue_iid", "match": map[string]interface{}{"value": gitlabIssueIID}},
			},
		},
	}
	data, _ := json.Marshal(payload)
	url := fmt.Sprintf("%s/collections/%s/points/delete", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, err := sd.client.Do(req)
	if err != nil {
		log.Printf("WARN dedup => close issue %d: %v", gitlabIssueIID, err)
		return
	}
	resp.Body.Close()
}

func (sd *SemanticDedup) embed(ctx context.Context, text string) ([]float64, error) {
	// Truncate for embedding (model has token limits)
	if len(text) > 1000 {
		text = text[:1000]
	}

	payload := map[string]interface{}{"input": []string{text}}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", sd.embedURL+"/embed", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := sd.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	if len(result.Embeddings) == 0 {
		return nil, fmt.Errorf("no embeddings returned")
	}

	// Convert float32 → float64 for Qdrant
	vec := make([]float64, len(result.Embeddings[0]))
	for i, v := range result.Embeddings[0] {
		vec[i] = float64(v)
	}
	return vec, nil
}

func (sd *SemanticDedup) searchSimilar(ctx context.Context, vec []float64) (bool, int, float64) {
	payload := map[string]interface{}{
		"vector":          vec,
		"limit":           1,
		"with_payload":    true,
		"score_threshold": similarityThresh,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points/search", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := sd.client.Do(req)
	if err != nil {
		return false, 0, 0
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result []struct {
			Score   float64                `json:"score"`
			Payload map[string]interface{} `json:"payload"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	if len(result.Result) == 0 {
		return false, 0, 0
	}

	match := result.Result[0]
	issueIID := 0
	if v, ok := match.Payload["issue_iid"].(float64); ok {
		issueIID = int(v)
	}
	return true, issueIID, match.Score
}

func (sd *SemanticDedup) upsertPoint(ctx context.Context, vec []float64, service, signalName, rootCause string, issueIID int) {
	// Use issue IID as the point ID for easy deletion
	// Truncate root cause for storage
	if len(rootCause) > 500 {
		rootCause = rootCause[:500]
	}

	payload := map[string]interface{}{
		"points": []map[string]interface{}{
			{
				"id":     issueIID,
				"vector": vec,
				"payload": map[string]interface{}{
					"service":     service,
					"signal_name": signalName,
					"root_cause":  rootCause,
					"issue_iid":   issueIID,
					"created_at":  time.Now().UTC().Format(time.RFC3339),
				},
			},
		},
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := sd.client.Do(req)
	if err != nil {
		log.Printf("WARN dedup => upsert: %v", err)
		return
	}
	resp.Body.Close()
}

func (sd *SemanticDedup) ensureCollection() {
	payload := map[string]interface{}{
		"vectors": map[string]interface{}{
			"size":     768,
			"distance": "Cosine",
		},
	}
	data, _ := json.Marshal(payload)
	ctx := context.Background()
	url := fmt.Sprintf("%s/collections/%s", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := sd.client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
}

// SyncClosures removes dedup entries for issues that have been closed in GitLab.
// Call periodically (e.g. every 10 minutes) to keep dedup store in sync.
func (sd *SemanticDedup) SyncClosures(ctx context.Context) {
	// Get all point IDs from the dedup store
	url := fmt.Sprintf("%s/collections/%s/points/scroll", sd.qdrantURL, collection)
	payload := map[string]interface{}{
		"limit":        100,
		"with_payload": true,
	}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := sd.client.Do(req)
	if err != nil {
		log.Printf("WARN dedup => sync closures scroll: %v", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result struct {
			Points []struct {
				ID      int                    `json:"id"`
				Payload map[string]interface{} `json:"payload"`
			} `json:"points"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	if len(result.Result.Points) == 0 {
		return
	}

	// Check each issue against GitLab
	removed := 0
	for _, pt := range result.Result.Points {
		issueIID := pt.ID
		service, _ := pt.Payload["service"].(string)

		if sd.isIssueClosed(ctx, sd.gitlabURL, sd.gitlabToken, issueIID, service) {
			sd.CloseIssue(ctx, issueIID)
			log.Printf("[neo] dedup: removed closed issue #%d (%s) from dedup store", issueIID, service)
			removed++
		}
	}

	if removed > 0 {
		log.Printf("[neo] dedup: sync removed %d closed issues", removed)
	}
}

func (sd *SemanticDedup) isIssueClosed(ctx context.Context, gitlabURL, token string, issueIID int, service string) bool {
	// Try to find the issue across projects — use the global issues API with iid filter
	// The issue IID is project-scoped, so we need to check the right project
	// For simplicity, check via global search
	url := fmt.Sprintf("%s/api/v4/issues?iids[]=%d&state=closed&scope=all", gitlabURL, issueIID)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("PRIVATE-TOKEN", token)

	resp, err := sd.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return false
	}

	var issues []struct {
		IID   int    `json:"iid"`
		State string `json:"state"`
	}
	body, _ := io.ReadAll(resp.Body)
	json.Unmarshal(body, &issues)

	// If we found a closed issue with this IID, it's been closed
	for _, iss := range issues {
		if iss.IID == issueIID && iss.State == "closed" {
			return true
		}
	}
	return false
}

// TrackedIssue represents an open issue being tracked in the dedup store.
type TrackedIssue struct {
	Service  string
	IssueIID int
}

// ListTrackedIssues scrolls the Qdrant neo_dedup collection and returns all tracked issues.
func (sd *SemanticDedup) ListTrackedIssues(ctx context.Context) []TrackedIssue {
	url := fmt.Sprintf("%s/collections/%s/points/scroll", sd.qdrantURL, collection)
	payload := map[string]interface{}{
		"limit":        200,
		"with_payload": true,
	}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := sd.client.Do(req)
	if err != nil {
		log.Printf("WARN dedup => list tracked issues: %v", err)
		return nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result struct {
			Points []struct {
				ID      int                    `json:"id"`
				Payload map[string]interface{} `json:"payload"`
			} `json:"points"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	var issues []TrackedIssue
	for _, pt := range result.Result.Points {
		service, _ := pt.Payload["service"].(string)
		issues = append(issues, TrackedIssue{
			Service:  service,
			IssueIID: pt.ID,
		})
	}
	return issues
}

// HydrateSummary returns a summary of the dedup store for logging.
func (sd *SemanticDedup) HydrateSummary(ctx context.Context) string {
	url := fmt.Sprintf("%s/collections/%s", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := sd.client.Do(req)
	if err != nil {
		return "dedup store unavailable"
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var info struct {
		Result struct {
			PointsCount int `json:"points_count"`
		} `json:"result"`
	}
	json.Unmarshal(body, &info)
	return fmt.Sprintf("%d open issues tracked", info.Result.PointsCount)
}

// SeedFromGitLab wipes the dedup store and reloads from GitLab's current open issues.
// Call this at startup so the dedup store always reflects ground truth.
func (sd *SemanticDedup) SeedFromGitLab(ctx context.Context, projectIDs map[string]int) {
	// Wipe the collection and recreate — ensures no stale entries
	delURL := fmt.Sprintf("%s/collections/%s", sd.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "DELETE", delURL, nil)
	resp, _ := sd.client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	sd.ensureCollection()

	// Query each project for open neo-agent issues
	totalSeeded := 0
	for service, pid := range projectIDs {
		issues := sd.fetchOpenNeoIssues(ctx, sd.gitlabURL, sd.gitlabToken, pid)
		for _, iss := range issues {
			// Build dedup text from the issue title (which contains service + root cause)
			dedupText := fmt.Sprintf("service:%s %s", service, iss.Title)
			vec, err := sd.embed(ctx, dedupText)
			if err != nil {
				continue
			}
			sd.upsertPoint(ctx, vec, service, "seeded", iss.Title, iss.IID)
			totalSeeded++
		}
	}
	log.Printf("[neo] dedup: seeded %d open issues from GitLab", totalSeeded)
}

type gitlabIssue struct {
	IID   int    `json:"iid"`
	Title string `json:"title"`
}

func (sd *SemanticDedup) fetchOpenNeoIssues(ctx context.Context, baseURL, token string, projectID int) []gitlabIssue {
	url := fmt.Sprintf("%s/api/v4/projects/%d/issues?state=opened&labels=neo-agent&per_page=100", baseURL, projectID)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("PRIVATE-TOKEN", token)

	resp, err := sd.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	// Check for non-200 responses
	if resp.StatusCode != 200 {
		return nil
	}

	var issues []gitlabIssue
	body, _ := io.ReadAll(resp.Body)
	json.Unmarshal(body, &issues)

	// Filter to only neo-filed issues (title starts with [NEO-)
	var neoIssues []gitlabIssue
	for _, iss := range issues {
		if strings.HasPrefix(iss.Title, "[NEO-") {
			neoIssues = append(neoIssues, iss)
		}
	}
	return neoIssues
}
