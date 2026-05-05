// CI/CD enricher — tracks deploys, pipeline runs, and config changes as change events.
// Feeds the correlation engine's change correlator.
package enricher

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// CICDEnricher discovers recent deploys and pipeline runs via gh/glab CLI.
type CICDEnricher struct {
	provider string // "github" or "gitlab"
	owner    string
	repos    []string
}

// NewCICDEnricher creates a CI/CD enricher.
func NewCICDEnricher(provider, owner string, repos []string) *CICDEnricher {
	return &CICDEnricher{provider: provider, owner: owner, repos: repos}
}

func (e *CICDEnricher) Name() string           { return "cicd" }
func (e *CICDEnricher) Interval() time.Duration { return 5 * time.Minute }

func (e *CICDEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	switch e.provider {
	case "github":
		for _, repo := range e.repos {
			changes := e.githubDeploys(ctx, repo)
			result.Changes = append(result.Changes, changes...)
		}
	case "gitlab":
		for _, repo := range e.repos {
			changes := e.gitlabDeploys(ctx, repo)
			result.Changes = append(result.Changes, changes...)
		}
	}

	return &result, nil
}

func (e *CICDEnricher) githubDeploys(ctx context.Context, repo string) []correlate.ChangeEvent {
	fullName := e.owner + "/" + repo

	// Recent workflow runs (completed in last hour)
	out, err := exec.CommandContext(ctx, "gh", "run", "list",
		"--repo", fullName,
		"--json", "databaseId,name,conclusion,headBranch,createdAt,event",
		"--limit", "10").Output()
	if err != nil {
		return nil
	}

	var runs []struct {
		Name       string    `json:"name"`
		Conclusion string    `json:"conclusion"`
		HeadBranch string    `json:"headBranch"`
		CreatedAt  time.Time `json:"createdAt"`
		Event      string    `json:"event"`
	}
	json.Unmarshal(out, &runs)

	cutoff := time.Now().Add(-1 * time.Hour)
	var changes []correlate.ChangeEvent
	for _, run := range runs {
		if run.CreatedAt.Before(cutoff) {
			continue
		}
		// Only track completed deploys on main/master
		branch := strings.ToLower(run.HeadBranch)
		if branch != "main" && branch != "master" {
			continue
		}

		changeType := "ci_run"
		if strings.Contains(strings.ToLower(run.Name), "deploy") {
			changeType = "deploy"
		}

		changes = append(changes, correlate.ChangeEvent{
			Time:    run.CreatedAt,
			Type:    changeType,
			Service: repo,
			Source:  "github-actions",
			Details: fmt.Sprintf("%s: %s (%s on %s)", run.Name, run.Conclusion, run.Event, run.HeadBranch),
		})
	}

	// Recent releases
	releaseOut, err := exec.CommandContext(ctx, "gh", "release", "list",
		"--repo", fullName,
		"--json", "tagName,publishedAt,name",
		"--limit", "3").Output()
	if err == nil {
		var releases []struct {
			TagName     string    `json:"tagName"`
			PublishedAt time.Time `json:"publishedAt"`
			Name        string    `json:"name"`
		}
		json.Unmarshal(releaseOut, &releases)

		for _, rel := range releases {
			if rel.PublishedAt.Before(cutoff) {
				continue
			}
			changes = append(changes, correlate.ChangeEvent{
				Time:    rel.PublishedAt,
				Type:    "release",
				Service: repo,
				Source:  "github",
				Details: fmt.Sprintf("release %s: %s", rel.TagName, rel.Name),
			})
		}
	}

	return changes
}

func (e *CICDEnricher) gitlabDeploys(ctx context.Context, repo string) []correlate.ChangeEvent {
	// Use glab CLI for GitLab pipelines
	out, err := exec.CommandContext(ctx, "glab", "ci", "list",
		"--repo", e.owner+"/"+repo,
		"--output", "json").Output()
	if err != nil {
		return nil
	}

	var pipelines []struct {
		ID        int       `json:"id"`
		Status    string    `json:"status"`
		Ref       string    `json:"ref"`
		Source    string    `json:"source"`
		CreatedAt time.Time `json:"created_at"`
	}
	json.Unmarshal(out, &pipelines)

	cutoff := time.Now().Add(-1 * time.Hour)
	var changes []correlate.ChangeEvent
	for _, p := range pipelines {
		if p.CreatedAt.Before(cutoff) {
			continue
		}
		changes = append(changes, correlate.ChangeEvent{
			Time:    p.CreatedAt,
			Type:    "deploy",
			Service: repo,
			Source:  "gitlab-ci",
			Details: fmt.Sprintf("pipeline #%d: %s (ref: %s, source: %s)", p.ID, p.Status, p.Ref, p.Source),
		})
	}

	return changes
}
