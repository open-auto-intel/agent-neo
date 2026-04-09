// Qdrant skill — query vector collections, check health, count points.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type QdrantSkill struct {
	baseURL string
	client  *http.Client
}

func NewQdrantSkill(baseURL string) *QdrantSkill {
	return &QdrantSkill{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *QdrantSkill) Name() string        { return "qdrant" }
func (s *QdrantSkill) Description() string  { return "Qdrant vector DB: list collections, point counts, health, collection info" }

func (s *QdrantSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "collections":
		return s.listCollections(ctx)
	case "count":
		return s.countPoints(ctx, input["collection"])
	case "info":
		return s.collectionInfo(ctx, input["collection"])
	case "health":
		return s.health(ctx)
	default:
		return Result{Success: false, Output: "op must be: collections, count, info, health"}, nil
	}
}

func (s *QdrantSkill) listCollections(ctx context.Context) (Result, error) {
	body, err := s.get(ctx, "/collections")
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	var resp struct {
		Result struct {
			Collections []struct {
				Name string `json:"name"`
			} `json:"collections"`
		} `json:"result"`
	}
	json.Unmarshal(body, &resp)

	var sb strings.Builder
	for _, c := range resp.Result.Collections {
		sb.WriteString("  " + c.Name + "\n")
	}
	return Result{Success: true, Output: sb.String(), Data: map[string]string{"count": fmt.Sprintf("%d", len(resp.Result.Collections))}}, nil
}

func (s *QdrantSkill) countPoints(ctx context.Context, collection string) (Result, error) {
	if collection == "" {
		return Result{Success: false, Output: "collection name required"}, nil
	}
	body, err := s.get(ctx, "/collections/"+collection)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	var resp struct {
		Result struct {
			PointsCount int `json:"points_count"`
			VectorsCount int `json:"vectors_count"`
		} `json:"result"`
	}
	json.Unmarshal(body, &resp)

	return Result{
		Success: true,
		Output:  fmt.Sprintf("%s: %d points, %d vectors", collection, resp.Result.PointsCount, resp.Result.VectorsCount),
		Data:    map[string]string{"points": fmt.Sprintf("%d", resp.Result.PointsCount)},
	}, nil
}

func (s *QdrantSkill) collectionInfo(ctx context.Context, collection string) (Result, error) {
	if collection == "" {
		return Result{Success: false, Output: "collection name required"}, nil
	}
	body, err := s.get(ctx, "/collections/"+collection)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	// Pretty-print the raw JSON
	var pretty json.RawMessage
	json.Unmarshal(body, &pretty)
	formatted, _ := json.MarshalIndent(pretty, "", "  ")

	output := string(formatted)
	if len(output) > 3000 {
		output = output[:3000] + "\n... (truncated)"
	}
	return Result{Success: true, Output: output}, nil
}

func (s *QdrantSkill) health(ctx context.Context) (Result, error) {
	body, err := s.get(ctx, "/healthz")
	if err != nil {
		return Result{Success: false, Output: "Qdrant unreachable: " + err.Error()}, nil
	}
	return Result{Success: true, Output: string(body)}, nil
}

func (s *QdrantSkill) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
