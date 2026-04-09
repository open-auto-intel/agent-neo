// Package queue defines the work queue interface for enterprise mode.
// Implementations: SQLite (default), MySQL, Redis, RabbitMQ, Kafka, SQS.
package queue

import (
	"context"
	"encoding/json"
	"time"
)

// WorkItem is a unit of work in the queue.
type WorkItem struct {
	ID           string            `json:"id"`
	Type         string            `json:"type"`     // investigate, hunt, fix, review
	Priority     int               `json:"priority"` // 0 = highest
	Payload      json.RawMessage   `json:"payload"`
	Requirements Requirements      `json:"requirements"`
	Scope        string            `json:"scope"`    // team/service this belongs to
	Created      time.Time         `json:"created"`
	Claimed      time.Time         `json:"claimed,omitempty"`
	Worker       string            `json:"worker,omitempty"`
	Status       string            `json:"status"` // pending, claimed, done, failed, dead
	Result       string            `json:"result,omitempty"`
	CostUSD      float64           `json:"cost_usd,omitempty"`
}

// Requirements describe what a worker needs to execute this item.
type Requirements struct {
	SSHHosts  []string `json:"ssh_hosts,omitempty"`
	Languages []string `json:"languages,omitempty"`
	Tools     []string `json:"tools,omitempty"`
}

// Queue is the work queue interface.
type Queue interface {
	// Enqueue adds a work item. Returns the assigned ID.
	Enqueue(ctx context.Context, item *WorkItem) (string, error)

	// Dequeue pulls the next work item matching the worker's capabilities.
	// Blocks up to timeout. Returns nil if nothing available.
	Dequeue(ctx context.Context, workerID string, capabilities Requirements, timeout time.Duration) (*WorkItem, error)

	// Ack marks a work item as successfully completed.
	Ack(ctx context.Context, itemID string, result string, costUSD float64) error

	// Nack marks a work item as failed. It may be retried.
	Nack(ctx context.Context, itemID string, reason string) error

	// Dead marks a work item as permanently failed (no retry).
	Dead(ctx context.Context, itemID string, reason string) error

	// Stats returns queue depth by type and status.
	Stats(ctx context.Context) (QueueStats, error)

	// Pending returns pending items (for admin visibility).
	Pending(ctx context.Context, workType string, limit int) ([]WorkItem, error)
}

// QueueStats is a summary of queue state.
type QueueStats struct {
	Pending  map[string]int `json:"pending"`  // type → count
	Claimed  map[string]int `json:"claimed"`
	Failed   map[string]int `json:"failed"`
	Done     int            `json:"done_today"`
	Workers  int            `json:"active_workers"`
}
