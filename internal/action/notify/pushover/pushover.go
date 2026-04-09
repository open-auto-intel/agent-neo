// Package pushover implements the Notifier interface via Pushover API.
package pushover

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const pushoverURL = "https://api.pushover.net/1/messages.json"

// Notifier sends alerts via Pushover.
type Notifier struct {
	token  string
	user   string
	client *http.Client
}

// New creates a Pushover notifier.
func New(token, user string) *Notifier {
	return &Notifier{
		token:  token,
		user:   user,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// Notify sends a normal-priority notification.
func (n *Notifier) Notify(ctx context.Context, title, message string, priority int) error {
	return n.send(ctx, title, message, priority, "")
}

// Siren sends an emergency notification (priority 2, siren sound, repeats until acknowledged).
func (n *Notifier) Siren(ctx context.Context, title, message string) error {
	return n.send(ctx, title, message, 2, "siren")
}

func (n *Notifier) send(ctx context.Context, title, message string, priority int, sound string) error {
	params := url.Values{
		"token":   {n.token},
		"user":    {n.user},
		"title":   {title},
		"message": {message},
		"html":    {"1"},
	}

	if priority != 0 {
		params.Set("priority", fmt.Sprintf("%d", priority))
	}
	if priority == 2 {
		params.Set("retry", "60")
		params.Set("expire", "3600")
	}
	if sound != "" {
		params.Set("sound", sound)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", pushoverURL, strings.NewReader(params.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("pushover send: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("pushover: HTTP %d", resp.StatusCode)
	}

	return nil
}
