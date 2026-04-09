// Package webhook implements the Notifier interface using generic webhooks.
// Compatible with Slack-style webhook payloads.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Notifier sends notifications via webhook (Slack-compatible).
type Notifier struct {
	webhookURL string
	channel    string
	client     *http.Client
}

// New creates a webhook notifier.
func New(webhookURL, channel string) *Notifier {
	return &Notifier{
		webhookURL: webhookURL,
		channel:    channel,
		client:     &http.Client{Timeout: 10 * time.Second},
	}
}

// Notify sends a standard notification.
func (n *Notifier) Notify(ctx context.Context, title, message string, priority int) error {
	return n.send(ctx, title, message)
}

// Siren sends an urgent notification.
func (n *Notifier) Siren(ctx context.Context, title, message string) error {
	return n.send(ctx, "🚨 "+title, message)
}

func (n *Notifier) send(ctx context.Context, title, message string) error {
	payload := map[string]interface{}{
		"text": fmt.Sprintf("*%s*\n%s", title, message),
	}
	if n.channel != "" {
		payload["channel"] = n.channel
	}

	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", n.webhookURL, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook notify: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("webhook HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
