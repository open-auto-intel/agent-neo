// Package grafana implements alert rule management via the Grafana HTTP API.
package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client manages Grafana alert rules.
type Client struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// New creates a Grafana API client.
func New(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

// ListAlertRules returns all provisioned alert rules.
func (c *Client) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/v1/provisioning/alert-rules", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("grafana list rules: HTTP %d: %s", resp.StatusCode, string(body))
	}

	var rules []AlertRule
	json.Unmarshal(body, &rules)
	return rules, nil
}

// GetFiringAlerts returns currently firing alerts from the alertmanager API.
func (c *Client) GetFiringAlerts(ctx context.Context) ([]FiringAlert, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/alertmanager/grafana/api/v2/alerts?active=true", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("grafana firing alerts: HTTP %d", resp.StatusCode)
	}

	var alerts []FiringAlert
	json.Unmarshal(body, &alerts)
	return alerts, nil
}

// CreateAnnotation adds an annotation to Grafana (visible on dashboards).
func (c *Client) CreateAnnotation(ctx context.Context, text string, tags []string) error {
	payload := map[string]interface{}{
		"text": text,
		"tags": tags,
	}
	data, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/annotations", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// AlertRule is a Grafana provisioned alert rule.
type AlertRule struct {
	UID         string            `json:"uid"`
	Title       string            `json:"title"`
	Condition   string            `json:"condition"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	For         string            `json:"for"`
}

// FiringAlert is a currently firing alert.
type FiringAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    string            `json:"startsAt"`
	Status      struct {
		State string `json:"state"`
	} `json:"status"`
}
