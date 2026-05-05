package correlate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// HistoryStore queries past investigations for similarity.
type HistoryStore interface {
	// SearchSimilar finds past investigations similar to the given text.
	// Returns (description, similarity_score, issue_reference) tuples.
	SearchSimilar(ctx context.Context, text string, limit int) ([]HistoryMatch, error)
}

// HistoryMatch is a similar past investigation.
type HistoryMatch struct {
	Description string
	Similarity  float64
	IssueRef    string // "JIRA-1234" or "https://github.com/org/repo/issues/42"
	Resolution  string // how it was fixed
}

// HistoricalCorrelator finds similar past incidents via vector similarity.
type HistoricalCorrelator struct {
	Store         HistoryStore
	MinSimilarity float64
	MaxResults    int
}

func NewHistoricalCorrelator(store HistoryStore, minSimilarity float64) *HistoricalCorrelator {
	return &HistoricalCorrelator{Store: store, MinSimilarity: minSimilarity, MaxResults: 5}
}

func (c *HistoricalCorrelator) Name() string { return "historical" }

func (c *HistoricalCorrelator) Correlate(ctx context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	if c.Store == nil {
		return nil, nil
	}

	var correlations []Correlation

	// Build a description of the current signal set for similarity search
	var signalDescs []string
	for _, sig := range signals {
		signalDescs = append(signalDescs, fmt.Sprintf("[%s] %s/%s: %s", sig.Source, sig.Service, sig.Name, sig.Message))
	}
	searchText := strings.Join(signalDescs, "\n")

	matches, err := c.Store.SearchSimilar(ctx, searchText, c.MaxResults)
	if err != nil {
		return nil, nil // non-fatal
	}

	for _, match := range matches {
		if match.Similarity < c.MinSimilarity {
			continue
		}

		evidence := []Evidence{
			{Source: "history:" + match.IssueRef, Detail: fmt.Sprintf("%.0f%% similar to past incident", match.Similarity*100)},
		}
		if match.Resolution != "" {
			evidence = append(evidence, Evidence{Source: "resolution", Detail: match.Resolution})
		}

		correlations = append(correlations, Correlation{
			Type:            "historical",
			Confidence:      match.Similarity,
			Signals:         signals,
			RootCause:       fmt.Sprintf("Matches past incident %s (%.0f%% similarity): %s", match.IssueRef, match.Similarity*100, match.Description),
			HistoricalMatch: match.IssueRef,
			Evidence:        evidence,
			SuggestedAction: match.Resolution,
			CreatedAt:       time.Now(),
		})
	}

	return correlations, nil
}
