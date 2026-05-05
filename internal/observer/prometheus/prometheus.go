// Package prometheus implements the observer interface for Prometheus.
// Queries are config-driven from neo.yaml, plus builtin infrastructure checks.
package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// QueryDef defines a user-configured Prometheus observation query.
type QueryDef struct {
	Name           string
	Query          string
	ThresholdAbove float64
	ThresholdBelow float64
	Severity       string // info, warn, critical
	Service        string
	Message        string
}

// Observer queries Prometheus for metric signals.
type Observer struct {
	baseURL string
	client  *http.Client
	queries []QueryDef
}

// New creates a Prometheus observer with the given queries.
func New(baseURL string, queries ...QueryDef) *Observer {
	return &Observer{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
		queries: queries,
	}
}

func (o *Observer) Name() string { return "prometheus" }

func (o *Observer) Healthy(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", o.baseURL+"/-/healthy", nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// Observe runs all configured queries and builtin infrastructure checks.
func (o *Observer) Observe(ctx context.Context) ([]observer.Signal, error) {
	var signals []observer.Signal

	// Builtin: node up/down
	if results, err := o.queryInstantMulti(ctx, "up"); err == nil {
		for _, r := range results {
			if r.Value == 0 {
				instance := r.Labels["instance"]
				job := r.Labels["job"]
				signals = append(signals, observer.Signal{
					Source:   "prometheus",
					Service:  "infrastructure",
					Name:     "node_down",
					Value:    0,
					Severity: observer.SeverityCritical,
					Message:  fmt.Sprintf("%s (%s) is down", instance, job),
					Labels:   map[string]string{"instance": instance, "job": job},
				})
			}
		}
	}

	// Builtin: memory pressure (>90%)
	memQuery := `100 - (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes * 100)`
	if results, err := o.queryInstantMulti(ctx, memQuery); err == nil {
		for _, r := range results {
			if r.Value > 90 {
				instance := r.Labels["instance"]
				signals = append(signals, observer.Signal{
					Source:   "prometheus",
					Service:  "infrastructure",
					Name:     "memory_pressure",
					Value:    r.Value,
					Severity: observer.SeverityWarn,
					Message:  fmt.Sprintf("memory usage %.1f%% on %s", r.Value, instance),
					Labels:   map[string]string{"instance": instance},
				})
			}
		}
	}

	// Builtin: disk pressure (>85%)
	diskQuery := `100 - (node_filesystem_avail_bytes{mountpoint="/"} / node_filesystem_size_bytes{mountpoint="/"} * 100)`
	if results, err := o.queryInstantMulti(ctx, diskQuery); err == nil {
		for _, r := range results {
			if r.Value > 85 {
				instance := r.Labels["instance"]
				signals = append(signals, observer.Signal{
					Source:   "prometheus",
					Service:  "infrastructure",
					Name:     "disk_pressure",
					Value:    r.Value,
					Severity: observer.SeverityWarn,
					Message:  fmt.Sprintf("disk usage %.1f%% on %s", r.Value, instance),
					Labels:   map[string]string{"instance": instance},
				})
			}
		}
	}

	// User-defined queries from config
	for _, q := range o.queries {
		val, err := o.queryInstant(ctx, q.Query)
		if err != nil {
			continue
		}

		triggered := false
		if q.ThresholdAbove > 0 && val > q.ThresholdAbove {
			triggered = true
		}
		if q.ThresholdBelow > 0 && val < q.ThresholdBelow {
			triggered = true
		}

		if triggered {
			sev := observer.SeverityWarn
			switch q.Severity {
			case "critical":
				sev = observer.SeverityCritical
			case "info":
				sev = observer.SeverityInfo
			}

			msg := q.Message
			if msg == "" {
				msg = fmt.Sprintf("%s = %.2f", q.Name, val)
			}

			signals = append(signals, observer.Signal{
				Source:   "prometheus",
				Service:  q.Service,
				Name:     q.Name,
				Value:    val,
				Severity: sev,
				Message:  msg,
			})
		}
	}

	log.Printf("[neo] prometheus: %d signals", len(signals))
	return signals, nil
}

// queryInstant runs a single PromQL instant query, returns scalar value.
func (o *Observer) queryInstant(ctx context.Context, query string) (float64, error) {
	u := fmt.Sprintf("%s/api/v1/query?query=%s", o.baseURL, url.QueryEscape(query))
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result promResponse
	json.Unmarshal(body, &result)

	if result.Status != "success" || len(result.Data.Result) == 0 {
		return 0, fmt.Errorf("no data")
	}

	if len(result.Data.Result[0].Value) < 2 {
		return 0, fmt.Errorf("no value")
	}

	return strconv.ParseFloat(fmt.Sprint(result.Data.Result[0].Value[1]), 64)
}

// queryInstantMulti runs a PromQL query that may return multiple time series.
func (o *Observer) queryInstantMulti(ctx context.Context, query string) ([]metricResult, error) {
	u := fmt.Sprintf("%s/api/v1/query?query=%s", o.baseURL, url.QueryEscape(query))
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result promResponse
	json.Unmarshal(body, &result)

	if result.Status != "success" {
		return nil, fmt.Errorf("query failed")
	}

	var results []metricResult
	for _, r := range result.Data.Result {
		if len(r.Value) < 2 {
			continue
		}
		val, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64)
		if err != nil {
			continue
		}
		results = append(results, metricResult{Labels: r.Metric, Value: val})
	}
	return results, nil
}

type promResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Value  []interface{}     `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

type metricResult struct {
	Labels map[string]string
	Value  float64
}
