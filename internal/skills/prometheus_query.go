// PrometheusQuery skill — run arbitrary PromQL queries.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type PrometheusQuerySkill struct {
	baseURL string
	client  *http.Client
}

func NewPrometheusQuerySkill(baseURL string) *PrometheusQuerySkill {
	return &PrometheusQuerySkill{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (s *PrometheusQuerySkill) Name() string        { return "prometheus-query" }
func (s *PrometheusQuerySkill) Description() string  { return "Run PromQL instant or range queries against Prometheus" }

func (s *PrometheusQuerySkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	query := input["query"]
	if query == "" {
		return Result{Success: false, Output: "no query specified"}, nil
	}

	queryType := input["type"] // "instant" or "range"
	if queryType == "" {
		queryType = "instant"
	}

	var apiPath string
	params := url.Values{"query": {query}}

	switch queryType {
	case "instant":
		apiPath = "/api/v1/query"
	case "range":
		apiPath = "/api/v1/query_range"
		start := input["start"]
		end := input["end"]
		step := input["step"]
		if start == "" {
			start = fmt.Sprintf("%d", time.Now().Add(-1*time.Hour).Unix())
		}
		if end == "" {
			end = fmt.Sprintf("%d", time.Now().Unix())
		}
		if step == "" {
			step = "60"
		}
		params.Set("start", start)
		params.Set("end", end)
		params.Set("step", step)
	default:
		return Result{Success: false, Output: "type must be 'instant' or 'range'"}, nil
	}

	u := s.baseURL + apiPath + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	var result struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string            `json:"resultType"`
			Result     []json.RawMessage `json:"result"`
		} `json:"data"`
	}
	json.Unmarshal(body, &result)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Status: %s, Type: %s, Results: %d\n", result.Status, result.Data.ResultType, len(result.Data.Result)))
	for i, r := range result.Data.Result {
		if i >= 20 {
			sb.WriteString(fmt.Sprintf("... and %d more\n", len(result.Data.Result)-20))
			break
		}
		sb.WriteString(string(r) + "\n")
	}

	return Result{
		Success: result.Status == "success",
		Output:  sb.String(),
		Data:    map[string]string{"results": fmt.Sprintf("%d", len(result.Data.Result))},
	}, nil
}
