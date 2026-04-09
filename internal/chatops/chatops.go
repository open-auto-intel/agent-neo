// Package chatops provides Slack/Teams bot integration.
// "@neo investigate the api latency" from a Slack channel triggers a Neo investigation.
package chatops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Bot handles incoming chat messages and dispatches Neo commands.
type Bot struct {
	token      string // Slack bot token
	dispatch   CommandDispatcher
	webhookURL string // for sending responses
}

// CommandDispatcher executes Neo commands triggered by chat.
type CommandDispatcher interface {
	Recon(ctx context.Context) (string, error)
	Investigate(ctx context.Context, signal string) (string, error)
	Status(ctx context.Context) (string, error)
	Hunt(ctx context.Context, target string) (string, error)
	Gaps(ctx context.Context) (string, error)
}

// NewBot creates a ChatOps bot.
func NewBot(token, webhookURL string, dispatch CommandDispatcher) *Bot {
	return &Bot{token: token, webhookURL: webhookURL, dispatch: dispatch}
}

// HandleSlackEvent processes incoming Slack events (mentions, commands).
func (b *Bot) HandleSlackEvent(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	// Slack URL verification challenge
	var challenge struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
	}
	if json.Unmarshal(body, &challenge) == nil && challenge.Type == "url_verification" {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(challenge.Challenge))
		return
	}

	// Parse event
	var event struct {
		Event struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Channel string `json:"channel"`
			User    string `json:"user"`
		} `json:"event"`
	}
	if json.Unmarshal(body, &event) != nil {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Only respond to app mentions
	if event.Event.Type != "app_mention" {
		w.WriteHeader(http.StatusOK)
		return
	}

	go b.handleCommand(event.Event.Channel, event.Event.Text, event.Event.User)
	w.WriteHeader(http.StatusOK)
}

func (b *Bot) handleCommand(channel, text, user string) {
	// Strip the @neo mention
	text = stripMention(text)
	text = strings.TrimSpace(text)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var response string
	var err error

	cmd := strings.Fields(text)
	if len(cmd) == 0 {
		response = "Usage: @neo recon | investigate <signal> | status | hunt <target> | gaps"
		b.sendMessage(channel, response)
		return
	}

	switch strings.ToLower(cmd[0]) {
	case "recon":
		response, err = b.dispatch.Recon(ctx)
	case "investigate":
		signal := strings.Join(cmd[1:], " ")
		response, err = b.dispatch.Investigate(ctx, signal)
	case "status":
		response, err = b.dispatch.Status(ctx)
	case "hunt":
		target := ""
		if len(cmd) > 1 {
			target = cmd[1]
		}
		response, err = b.dispatch.Hunt(ctx, target)
	case "gaps":
		response, err = b.dispatch.Gaps(ctx)
	case "help":
		response = "Commands: recon, investigate, status, hunt, gaps, help"
	default:
		response = fmt.Sprintf("Unknown command: %s. Try: recon, investigate, status, hunt, gaps", cmd[0])
	}

	if err != nil {
		response = fmt.Sprintf("Error: %v", err)
	}

	b.sendMessage(channel, response)
}

func (b *Bot) sendMessage(channel, text string) {
	if b.webhookURL != "" {
		// Slack webhook
		payload := fmt.Sprintf(`{"channel":"%s","text":"%s"}`, channel, escapeSlack(text))
		http.Post(b.webhookURL, "application/json", strings.NewReader(payload))
		return
	}

	if b.token != "" {
		// Slack API
		payload := fmt.Sprintf(`{"channel":"%s","text":"%s"}`, channel, escapeSlack(text))
		req, _ := http.NewRequest("POST", "https://slack.com/api/chat.postMessage", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+b.token)
		req.Header.Set("Content-Type", "application/json")
		http.DefaultClient.Do(req)
		return
	}

	log.Printf("[chatops] no delivery method configured, message: %s", text[:min(len(text), 100)])
}

func stripMention(text string) string {
	// Slack mentions look like <@U12345> or <@U12345|neo>
	if idx := strings.Index(text, ">"); idx >= 0 {
		return text[idx+1:]
	}
	return text
}

func escapeSlack(s string) string {
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
