// Embed skill — interact with the FastEmbed embedding service and perform
// semantic operations: health check, test embeddings, similarity search
// (combines embed + qdrant), and vector math.
//
// Architecture: embedding service serving nomic-embed-text-v1.5 (768 dims).
// Used by optimizer for winning mutation RAG and by neo-agent for incident similarity.
package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

type EmbedSkill struct {
	embedURL  string
	qdrantURL string
	client    *http.Client
}

func NewEmbedSkill(embedURL, qdrantURL string) *EmbedSkill {
	return &EmbedSkill{
		embedURL:  embedURL,
		qdrantURL: qdrantURL,
		client:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *EmbedSkill) Name() string        { return "embed" }
func (s *EmbedSkill) Description() string  { return "Embedding service: health, test embed, similarity search, cosine similarity, collection stats" }

func (s *EmbedSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "health":
		return s.health(ctx)
	case "embed":
		return s.testEmbed(ctx, input["text"])
	case "search":
		return s.similaritySearch(ctx, input["text"], input["collection"])
	case "cosine":
		return s.cosineSimilarity(ctx, input["text_a"], input["text_b"])
	case "stats":
		return s.collectionStats(ctx)
	default:
		return Result{Success: false, Output: "op must be: health, embed, search, cosine, stats"}, nil
	}
}

func (s *EmbedSkill) health(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.embedURL+"/health", nil)
	start := time.Now()
	resp, err := s.client.Do(req)
	latency := time.Since(start)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("embed service unreachable: %v", err)}, nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Embed service: %s (latency: %v)\nModel: nomic-embed-text-v1.5 (768 dims)", string(body), latency.Round(time.Millisecond)),
		Data:    map[string]string{"status": string(body), "latency_ms": fmt.Sprintf("%d", latency.Milliseconds())},
	}, nil
}

func (s *EmbedSkill) testEmbed(ctx context.Context, text string) (Result, error) {
	if text == "" {
		return Result{Success: false, Output: "text required"}, nil
	}

	vec, err := s.embed(ctx, text)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	// Show first 10 dimensions as preview
	preview := make([]string, 0, 10)
	for i := 0; i < 10 && i < len(vec); i++ {
		preview = append(preview, fmt.Sprintf("%.4f", vec[i]))
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Embedded: %d dimensions\nPreview: [%s, ...]\nMagnitude: %.4f", len(vec), strings.Join(preview, ", "), magnitude(vec)),
		Data:    map[string]string{"dimensions": fmt.Sprintf("%d", len(vec))},
	}, nil
}

func (s *EmbedSkill) similaritySearch(ctx context.Context, text, collection string) (Result, error) {
	if text == "" {
		return Result{Success: false, Output: "text required"}, nil
	}
	if collection == "" {
		collection = "winning_mutations"
	}

	vec, err := s.embed(ctx, text)
	if err != nil {
		return Result{Success: false, Output: "embed: " + err.Error()}, nil
	}

	// Convert float32 to float64 for JSON
	vec64 := make([]float64, len(vec))
	for i, v := range vec {
		vec64[i] = float64(v)
	}

	payload := map[string]interface{}{
		"vector":       vec64,
		"limit":        5,
		"with_payload": true,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points/search", s.qdrantURL, collection)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: "qdrant search: " + err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result []struct {
			ID      interface{}            `json:"id"`
			Score   float64                `json:"score"`
			Payload map[string]interface{} `json:"payload"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Top %d matches in %s:\n", len(result.Result), collection))
	for i, r := range result.Result {
		sb.WriteString(fmt.Sprintf("  %d. score=%.4f id=%v\n", i+1, r.Score, r.ID))
		for k, v := range r.Payload {
			val := fmt.Sprintf("%v", v)
			if len(val) > 100 {
				val = val[:100] + "..."
			}
			sb.WriteString(fmt.Sprintf("     %s: %s\n", k, val))
		}
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *EmbedSkill) cosineSimilarity(ctx context.Context, textA, textB string) (Result, error) {
	if textA == "" || textB == "" {
		return Result{Success: false, Output: "text_a and text_b required"}, nil
	}

	vecA, err := s.embed(ctx, textA)
	if err != nil {
		return Result{Success: false, Output: "embed A: " + err.Error()}, nil
	}
	vecB, err := s.embed(ctx, textB)
	if err != nil {
		return Result{Success: false, Output: "embed B: " + err.Error()}, nil
	}

	sim := cosine(vecA, vecB)

	interpretation := "unrelated"
	if sim > 0.9 {
		interpretation = "near-identical"
	} else if sim > 0.8 {
		interpretation = "very similar"
	} else if sim > 0.7 {
		interpretation = "similar"
	} else if sim > 0.5 {
		interpretation = "somewhat related"
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Cosine similarity: %.4f (%s)\nA: %q\nB: %q", sim, interpretation, textA, textB),
		Data:    map[string]string{"similarity": fmt.Sprintf("%.4f", sim)},
	}, nil
}

func (s *EmbedSkill) collectionStats(ctx context.Context) (Result, error) {
	// List all collections and their point counts
	req, _ := http.NewRequestWithContext(ctx, "GET", s.qdrantURL+"/collections", nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: "qdrant: " + err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result struct {
			Collections []struct {
				Name string `json:"name"`
			} `json:"collections"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	var sb strings.Builder
	for _, c := range result.Result.Collections {
		// Get point count
		req2, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/collections/%s", s.qdrantURL, c.Name), nil)
		resp2, err := s.client.Do(req2)
		if err != nil {
			sb.WriteString(fmt.Sprintf("  %-25s ERROR\n", c.Name))
			continue
		}
		body2, _ := io.ReadAll(resp2.Body)
		resp2.Body.Close()

		var info struct {
			Result struct {
				PointsCount  int `json:"points_count"`
				VectorsCount int `json:"vectors_count"`
			} `json:"result"`
		}
		json.Unmarshal(body2, &info)
		sb.WriteString(fmt.Sprintf("  %-25s points=%d vectors=%d\n", c.Name, info.Result.PointsCount, info.Result.VectorsCount))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *EmbedSkill) embed(ctx context.Context, text string) ([]float32, error) {
	payload := map[string]interface{}{
		"input": []string{text},
	}
	data, _ := json.Marshal(payload)

	req, _ := http.NewRequestWithContext(ctx, "POST", s.embedURL+"/embed", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("embed HTTP %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if len(result.Embeddings) == 0 {
		return nil, fmt.Errorf("embed returned 0 vectors")
	}
	return result.Embeddings[0], nil
}

func magnitude(v []float32) float64 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	return math.Sqrt(sum)
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var dot, magA, magB float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		magA += float64(a[i]) * float64(a[i])
		magB += float64(b[i]) * float64(b[i])
	}
	if magA == 0 || magB == 0 {
		return 0
	}
	return dot / (math.Sqrt(magA) * math.Sqrt(magB))
}
