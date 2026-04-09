// LokiQuery skill — run LogQL queries against Loki for log analysis.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type LokiQuerySkill struct {
	baseURL string
	client  *http.Client
}

func NewLokiQuerySkill(baseURL string) *LokiQuerySkill {
	return &LokiQuerySkill{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (s *LokiQuerySkill) Name() string        { return "loki-query" }
func (s *LokiQuerySkill) Description() string  { return "Run LogQL queries against Loki — search logs by service, pattern, time range" }

func (s *LokiQuerySkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	query := input["query"]
	if query == "" {
		// Convenience: build query from service + pattern
		service := input["service"]
		pattern := input["pattern"]
		if service == "" {
			return Result{Success: false, Output: "provide 'query' (LogQL) or 'service' + 'pattern'"}, nil
		}
		query = fmt.Sprintf(`{service="%s"}`, service)
		if pattern != "" {
			query += fmt.Sprintf(` |= "%s"`, pattern)
		}
	}

	window := input["window"]
	if window == "" {
		window = "15m"
	}
	dur, err := time.ParseDuration(window)
	if err != nil {
		dur = 15 * time.Minute
	}

	limit := input["limit"]
	if limit == "" {
		limit = "50"
	}

	end := time.Now()
	start := end.Add(-dur)

	params := url.Values{
		"query":     {query},
		"start":     {strconv.FormatInt(start.UnixNano(), 10)},
		"end":       {strconv.FormatInt(end.UnixNano(), 10)},
		"limit":     {limit},
		"direction": {"backward"},
	}

	u := s.baseURL + "/loki/api/v1/query_range?" + params.Encode()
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
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	json.Unmarshal(body, &result)

	var sb strings.Builder
	totalLines := 0
	for _, stream := range result.Data.Result {
		for _, v := range stream.Values {
			if len(v) >= 2 && totalLines < 100 {
				sb.WriteString(v[1] + "\n")
				totalLines++
			}
		}
	}

	if totalLines == 0 {
		sb.WriteString("(no matching log lines)\n")
	}

	return Result{
		Success: result.Status == "success",
		Output:  sb.String(),
		Data:    map[string]string{"lines": fmt.Sprintf("%d", totalLines)},
	}, nil
}
