// Package dedup — training data collection for future model fine-tuning.
// Every Neo interaction (investigation, code fix, review, resolution) is stored
// in Qdrant neo_training collection. Used for:
// 1. Similar-past lookups before calling the LLM
// 2. Future fine-tuning dataset export
package dedup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

const trainingCollection = "neo_training"

// TrainingStore manages the training data collection in Qdrant.
type TrainingStore struct {
	embedURL  string
	qdrantURL string
	client    *http.Client
}

// NewTrainingStore creates a training data store.
func NewTrainingStore(embedURL, qdrantURL string) *TrainingStore {
	ts := &TrainingStore{
		embedURL:  embedURL,
		qdrantURL: qdrantURL,
		client:    &http.Client{Timeout: 10 * time.Second},
	}
	ts.ensureCollection()
	return ts
}

// TrainingPoint represents a single training example.
type TrainingPoint struct {
	Type           string `json:"type"`            // investigation, code_fix, review, resolution, comment
	IssueIID       int    `json:"issue_iid"`
	Service        string `json:"service"`
	SignalName     string `json:"signal_name"`
	Severity       string `json:"severity"`
	Context        string `json:"context"`         // full issue/signal description
	ToolTranscript string `json:"tool_transcript"` // tool calls + results
	CodeDiff       string `json:"code_diff"`       // patch (for code_fix type)
	ReviewFeedback string `json:"review_feedback"` // review result (for review type)
	Resolution     string `json:"resolution"`      // how resolved
	Outcome        string `json:"outcome"`         // suppress, fix, config_change, expected, escalate
	Timestamp      string `json:"timestamp"`
}

// Record stores a training point with its embedding.
func (ts *TrainingStore) Record(ctx context.Context, point TrainingPoint) error {
	if point.Timestamp == "" {
		point.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}

	// Build embedding text from context + outcome
	embedText := fmt.Sprintf("service:%s signal:%s %s outcome:%s %s",
		point.Service, point.SignalName, point.Context, point.Outcome, point.Resolution)
	if len(embedText) > 1000 {
		embedText = embedText[:1000]
	}

	vec, err := ts.embed(ctx, embedText)
	if err != nil {
		log.Printf("WARN training => embed: %v", err)
		return err
	}

	// Use timestamp-based ID to avoid collisions
	pointID := time.Now().UnixNano() / 1000000 // millisecond precision

	payload := map[string]interface{}{
		"points": []map[string]interface{}{
			{
				"id":      pointID,
				"vector":  vec,
				"payload": point,
			},
		},
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points", ts.qdrantURL, trainingCollection)
	req, _ := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := ts.client.Do(req)
	if err != nil {
		return fmt.Errorf("training store upsert: %w", err)
	}
	resp.Body.Close()

	log.Printf("[neo] training: recorded %s for %s/%s (#%d)", point.Type, point.Service, point.SignalName, point.IssueIID)
	return nil
}

// SearchSimilar finds past training points similar to the given query.
func (ts *TrainingStore) SearchSimilar(ctx context.Context, query string, limit int) ([]TrainingPoint, error) {
	if len(query) > 1000 {
		query = query[:1000]
	}

	vec, err := ts.embed(ctx, query)
	if err != nil {
		return nil, err
	}

	payload := map[string]interface{}{
		"vector":          vec,
		"limit":           limit,
		"with_payload":    true,
		"score_threshold": 0.75, // lower than dedup threshold — we want relevant matches, not exact
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points/search", ts.qdrantURL, trainingCollection)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := ts.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result []struct {
			Score   float64       `json:"score"`
			Payload TrainingPoint `json:"payload"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	var points []TrainingPoint
	for _, r := range result.Result {
		points = append(points, r.Payload)
	}
	return points, nil
}

// Count returns the number of training points stored.
func (ts *TrainingStore) Count(ctx context.Context) int {
	url := fmt.Sprintf("%s/collections/%s", ts.qdrantURL, trainingCollection)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := ts.client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var info struct {
		Result struct {
			PointsCount int `json:"points_count"`
		} `json:"result"`
	}
	json.Unmarshal(body, &info)
	return info.Result.PointsCount
}

func (ts *TrainingStore) ensureCollection() {
	payload := map[string]interface{}{
		"vectors": map[string]interface{}{
			"size":     768,
			"distance": "Cosine",
		},
	}
	data, _ := json.Marshal(payload)
	ctx := context.Background()
	url := fmt.Sprintf("%s/collections/%s", ts.qdrantURL, trainingCollection)
	req, _ := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := ts.client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
}

func (ts *TrainingStore) embed(ctx context.Context, text string) ([]float64, error) {
	payload := map[string]interface{}{"input": []string{text}}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", ts.embedURL+"/embed", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := ts.client.Do(req)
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

	vec := make([]float64, len(result.Embeddings[0]))
	for i, v := range result.Embeddings[0] {
		vec[i] = float64(v)
	}
	return vec, nil
}
