// PushgatewaySkill — push and manage Prometheus metrics via Pushgateway.
// Enforces strict label hygiene: only static, bounded-cardinality labels allowed.
// Dynamic values (profile names, error messages, timestamps) are FORBIDDEN in labels.
package skills

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// PushgatewaySkill manages Prometheus metrics via Pushgateway.
type PushgatewaySkill struct {
	pushgatewayURL string
	client         *http.Client
}

func NewPushgatewaySkill(pushgatewayURL string) *PushgatewaySkill {
	return &PushgatewaySkill{
		pushgatewayURL: pushgatewayURL,
		client:         &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *PushgatewaySkill) Name() string { return "pushgateway" }
func (s *PushgatewaySkill) Description() string {
	return "Push/delete Prometheus metrics via Pushgateway. Enforces label safety — no dynamic values in labels."
}

// allowedLabelKeys — only these labels may be used. Bounded cardinality.
var allowedLabelKeys = map[string]bool{
	"service":   true, // bounded cardinality — your service names
	"host":      true, // bounded cardinality
	"instance":  true, // same as host
	"timeframe": true, // 7 values (1m, 5m, 15m, 1h, 4h, daily, weekly)
	"severity":  true, // 3 values (info, warn, critical)
	"state":     true, // 5 values (seeding, optimizing, lhc, soaking, live)
	"tier":      true, // 3 values (t1, t2, t3)
	"observer":  true, // 7 values (prometheus, grafana, mysql, optimizer, systemd, loki, gitlab)
	"category":  true, // 4 values (data_pipeline, trading, optimizer, infrastructure)
}

// forbiddenLabelPatterns — values that look dynamic are rejected.
var forbiddenLabelPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^\d{4}-`),              // timestamps: 2026-04-08
	regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+`),  // IP addresses
	regexp.MustCompile(`^[a-f0-9]{8,}`),         // hashes/UUIDs
	regexp.MustCompile(`error|Error|ERROR`),      // error messages as values
	regexp.MustCompile(`\s{2,}`),                 // multi-space (likely prose)
}

// allowedLabelValues — for labels with known bounded values.
var allowedLabelValues = map[string]map[string]bool{
	"service": {
		// Service labels loaded from configuration
	},
	"host": {
		// Host validation loaded from configuration
	},
	"timeframe": {
		"1m": true, "5m": true, "15m": true, "1h": true, "4h": true, "daily": true, "weekly": true,
	},
	"severity": {"info": true, "warn": true, "critical": true},
	"state":    {"seeding": true, "optimizing": true, "lhc": true, "soaking": true, "live": true},
	"tier":     {"t1": true, "t2": true, "t3": true},
}

func (s *PushgatewaySkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "push":
		return s.pushMetric(ctx, input)
	case "delete":
		return s.deleteMetric(ctx, input)
	case "list":
		return s.listMetrics(ctx)
	default:
		return Result{Success: false, Output: "op must be: push, delete, list"}, nil
	}
}

// pushMetric pushes a gauge metric to Pushgateway.
// Required: metric (name), value, job
// Optional: labels as key=value pairs (e.g. service=my-service)
func (s *PushgatewaySkill) pushMetric(ctx context.Context, input map[string]string) (Result, error) {
	metric := input["metric"]
	value := input["value"]
	job := input["job"]

	if metric == "" || value == "" || job == "" {
		return Result{Success: false, Output: "required: metric (name), value (number), job (grouping key)"}, nil
	}

	// Validate metric name: must be snake_case, start with neo_
	if !isValidMetricName(metric) {
		return Result{Success: false, Output: fmt.Sprintf("invalid metric name %q — must be snake_case starting with neo_ (e.g. neo_memory_pressure_pct)", metric)}, nil
	}

	// Parse and validate labels
	labels, err := parseAndValidateLabels(input)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	// Build Prometheus text format
	body := fmt.Sprintf("# HELP %s Auto-created by Neo agent\n# TYPE %s gauge\n%s", metric, metric, metric)
	if len(labels) > 0 {
		var labelParts []string
		for k, v := range labels {
			labelParts = append(labelParts, fmt.Sprintf("%s=%q", k, v))
		}
		body += "{" + strings.Join(labelParts, ",") + "}"
	}
	body += " " + value + "\n"

	// Push to pushgateway
	url := fmt.Sprintf("%s/metrics/job/%s", s.pushgatewayURL, job)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "text/plain")

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("push failed: %v", err)}, nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		respBody, _ := io.ReadAll(resp.Body)
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody))}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Pushed %s=%s (job=%s, labels=%v)", metric, value, job, labels),
		Data:    map[string]string{"metric": metric, "value": value, "job": job},
	}, nil
}

// deleteMetric removes a metric group from Pushgateway.
func (s *PushgatewaySkill) deleteMetric(ctx context.Context, input map[string]string) (Result, error) {
	job := input["job"]
	if job == "" {
		return Result{Success: false, Output: "job required"}, nil
	}

	url := fmt.Sprintf("%s/metrics/job/%s", s.pushgatewayURL, job)
	req, _ := http.NewRequestWithContext(ctx, "DELETE", url, nil)

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("delete failed: %v", err)}, nil
	}
	resp.Body.Close()

	return Result{Success: true, Output: fmt.Sprintf("Deleted metrics for job=%s", job)}, nil
}

// listMetrics returns all metric families currently in Pushgateway.
func (s *PushgatewaySkill) listMetrics(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.pushgatewayURL+"/metrics", nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	// Extract just the metric names (lines starting with "# HELP" or "# TYPE")
	var names []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "# HELP ") {
			parts := strings.SplitN(line, " ", 4)
			if len(parts) >= 3 {
				names = append(names, parts[2])
			}
		}
	}

	output := fmt.Sprintf("Pushgateway metrics: %d families\n", len(names))
	for _, n := range names {
		output += "  " + n + "\n"
	}

	return Result{Success: true, Output: output, Data: map[string]string{"count": fmt.Sprintf("%d", len(names))}}, nil
}

// --- Validation ---

var validMetricName = regexp.MustCompile(`^neo_[a-z][a-z0-9_]*$`)

func isValidMetricName(name string) bool {
	return validMetricName.MatchString(name)
}

// parseAndValidateLabels extracts label_* keys from input and validates them.
func parseAndValidateLabels(input map[string]string) (map[string]string, error) {
	labels := make(map[string]string)

	for k, v := range input {
		if !strings.HasPrefix(k, "label_") {
			continue
		}
		labelKey := strings.TrimPrefix(k, "label_")

		// Check: is this label key allowed?
		if !allowedLabelKeys[labelKey] {
			return nil, fmt.Errorf("label %q not allowed — only: %s", labelKey, allowedLabelKeysList())
		}

		// Check: is the value bounded?
		if allowed, ok := allowedLabelValues[labelKey]; ok {
			if !allowed[v] {
				return nil, fmt.Errorf("label %s=%q not allowed — valid values: %v", labelKey, v, allowedValuesForKey(labelKey))
			}
		}

		// Check: does the value look dynamic?
		for _, pattern := range forbiddenLabelPatterns {
			if pattern.MatchString(v) {
				return nil, fmt.Errorf("label %s=%q looks dynamic (matched forbidden pattern) — dynamic values must go in metric value, not labels", labelKey, v)
			}
		}

		labels[labelKey] = v
	}

	return labels, nil
}

func allowedLabelKeysList() string {
	var keys []string
	for k := range allowedLabelKeys {
		keys = append(keys, k)
	}
	return strings.Join(keys, ", ")
}

func allowedValuesForKey(key string) []string {
	var vals []string
	if allowed, ok := allowedLabelValues[key]; ok {
		for v := range allowed {
			vals = append(vals, v)
		}
	}
	return vals
}
