// Package loki implements the observer interface for Grafana Loki.
// Service names are loaded from configuration, not hardcoded.
package loki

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

// Observer queries Loki for log-based signals.
type Observer struct {
	baseURL  string
	services []string
	client   *http.Client
}

// New creates a Loki observer that checks the given services for error patterns.
func New(baseURL string, services ...string) *Observer {
	return &Observer{
		baseURL:  baseURL,
		services: services,
		client:   &http.Client{Timeout: 10 * time.Second},
	}
}

func (o *Observer) Name() string { return "loki" }

func (o *Observer) Healthy(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", o.baseURL+"/ready", nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// Observe checks each configured service for ERROR/FATAL/panic log lines.
func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	for _, svc := range o.services {
		query := fmt.Sprintf(`count_over_time({service="%s"} |= "ERROR" [10m])`, svc)
		count, err := o.queryScalar(ctx, query)
		if err != nil {
			continue
		}

		if count > 10 {
			signals = append(signals, observer.Signal{
				Source:   "loki",
				Service:  svc,
				Name:     "error_log_spike",
				Value:    count,
				Severity: observer.SeverityWarn,
				Message:  fmt.Sprintf("%s: %.0f ERROR lines in last 10m", svc, count),
				Labels:   map[string]string{"service": svc},
			})
		}

		fatalQuery := fmt.Sprintf(`count_over_time({service="%s"} |= "FATAL" [10m])`, svc)
		fatalCount, _ := o.queryScalar(ctx, fatalQuery)
		if fatalCount > 0 {
			signals = append(signals, observer.Signal{
				Source:   "loki",
				Service:  svc,
				Name:     "fatal_log_detected",
				Value:    fatalCount,
				Severity: observer.SeverityCritical,
				Message:  fmt.Sprintf("%s: %.0f FATAL lines in last 10m", svc, fatalCount),
				Labels:   map[string]string{"service": svc},
			})
		}

		panicQuery := fmt.Sprintf(`count_over_time({service="%s"} |~ "panic|runtime error|out of memory" [10m])`, svc)
		panicCount, _ := o.queryScalar(ctx, panicQuery)
		if panicCount > 0 {
			signals = append(signals, observer.Signal{
				Source:   "loki",
				Service:  svc,
				Name:     "panic_detected",
				Value:    panicCount,
				Severity: observer.SeverityCritical,
				Message:  fmt.Sprintf("%s: %.0f panic/OOM lines in last 10m", svc, panicCount),
				Labels:   map[string]string{"service": svc},
			})
		}
	}

	log.Printf("[neo] loki: %d signals from %d services", len(signals), len(o.services))
	return signals, nil
}

func (o *Observer) queryScalar(ctx context.Context, query string) (float64, error) {
	u := fmt.Sprintf("%s/loki/api/v1/query?query=%s", o.baseURL, url.QueryEscape(query))
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []interface{} `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	json.Unmarshal(body, &result)

	if result.Status != "success" || len(result.Data.Result) == 0 {
		return 0, fmt.Errorf("no data")
	}

	if len(result.Data.Result[0].Value) < 2 {
		return 0, fmt.Errorf("no value")
	}

	var val float64
	switch v := result.Data.Result[0].Value[1].(type) {
	case string:
		fmt.Sscanf(v, "%f", &val)
	case float64:
		val = v
	}
	return val, nil
}
