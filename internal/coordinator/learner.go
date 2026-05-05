// Package coordinator — learning loop.
// When issues are closed, Neo extracts patterns and adds them to the pattern library.
// Human-guided learning via @neo commands in issue comments.
package coordinator

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/action/issues/gitlab"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	"github.com/open-auto-intel/agent-neo/internal/patterns"
)

// learnFromClosure extracts a pattern from a closed issue and adds it to the library.
func (c *Coordinator) learnFromClosure(ctx context.Context, projectID, issueIID int, service, title string) {
	if c.patternLib == nil {
		return
	}

	observer, signalName := parseTitleComponents(title)
	if signalName == "" {
		return // can't parse — old format title, skip
	}

	// Already have a pattern for this?
	if _, ok := c.patternLib.Match(makeProbeSignal(observer, service, signalName)); ok {
		return
	}

	// Read closing comments to determine resolution type
	notes, err := c.issues.GetIssueNotes(ctx, projectID, issueIID, 0, c.gitlabUsername)
	if err != nil {
		return
	}

	action, reason := classifyResolution(notes)

	p := patterns.Pattern{
		Signal:      signalName,
		Observer:    observer,
		Service:     service,
		Action:      action,
		Reason:      reason,
		LearnedFrom: fmt.Sprintf("#%d", issueIID),
		Added:       time.Now().UTC().Format("2006-01-02"),
	}

	if err := c.patternLib.AddPattern(service, p, c.neoMDs); err != nil {
		log.Printf("WARN learner => add pattern: %v", err)
		return
	}

	log.Printf("[neo] learned: %s %s/%s for %s (from #%d)", action, observer, signalName, service, issueIID)
}

// handleNeoCommand processes @neo directives in issue comments.
func (c *Coordinator) handleNeoCommand(ctx context.Context, service string, projectID, issueIID int, command string) {
	if c.patternLib == nil {
		return
	}

	issue, err := c.issues.GetIssue(ctx, projectID, issueIID)
	if err != nil {
		return
	}

	observer, signalName := parseTitleComponents(issue.Title)
	if signalName == "" {
		c.issues.CommentOnIssueInProject(ctx, service, issueIID,
			"Could not parse signal from title — @neo commands require deterministic title format.")
		return
	}

	command = strings.TrimSpace(strings.ToLower(command))

	var p patterns.Pattern
	var msg string

	switch {
	case command == "suppress":
		p = patterns.Pattern{
			Signal: signalName, Observer: observer, Service: service,
			Action: "suppress", Reason: fmt.Sprintf("suppressed by human on #%d", issueIID),
			LearnedFrom: fmt.Sprintf("#%d", issueIID), Added: time.Now().UTC().Format("2006-01-02"),
		}
		msg = fmt.Sprintf("Learned: will suppress `%s/%s` for `%s`.", observer, signalName, service)

	case strings.HasPrefix(command, "severity "):
		sev := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(command, "severity ")))
		p = patterns.Pattern{
			Signal: signalName, Observer: observer, Service: service,
			Action: "annotate", SeverityCap: sev,
			Reason:      fmt.Sprintf("severity capped to %s by human on #%d", sev, issueIID),
			LearnedFrom: fmt.Sprintf("#%d", issueIID), Added: time.Now().UTC().Format("2006-01-02"),
		}
		msg = fmt.Sprintf("Learned: will cap `%s/%s` severity to %s.", observer, signalName, sev)

	case strings.HasPrefix(command, "context:"):
		ctxText := strings.TrimSpace(strings.TrimPrefix(command, "context:"))
		p = patterns.Pattern{
			Signal: signalName, Observer: observer, Service: service,
			Action: "annotate", Context: ctxText,
			Reason:      fmt.Sprintf("context added by human on #%d", issueIID),
			LearnedFrom: fmt.Sprintf("#%d", issueIID), Added: time.Now().UTC().Format("2006-01-02"),
		}
		msg = fmt.Sprintf("Learned: will inject context for `%s/%s`.", observer, signalName)

	default:
		c.issues.CommentOnIssueInProject(ctx, service, issueIID,
			"Unknown @neo command. Available:\n- `@neo suppress`\n- `@neo severity P5`\n- `@neo context: <text>`")
		return
	}

	if err := c.patternLib.AddPattern(service, p, c.neoMDs); err != nil {
		c.issues.CommentOnIssueInProject(ctx, service, issueIID, "Failed to learn: "+err.Error())
		return
	}
	c.issues.CommentOnIssueInProject(ctx, service, issueIID, msg)
	log.Printf("[neo] learned via @neo command: %s", msg)
}

// parseTitleComponents extracts observer and signal from deterministic title.
// "[NEO-P2]:prometheus infrastructure/memory_pressure" → ("prometheus", "memory_pressure")
func parseTitleComponents(title string) (string, string) {
	colonIdx := strings.Index(title, "]:")
	if colonIdx < 0 {
		return "", ""
	}
	rest := title[colonIdx+2:]
	spaceIdx := strings.Index(rest, " ")
	if spaceIdx < 0 {
		return "", ""
	}
	observer := rest[:spaceIdx]
	slashIdx := strings.LastIndex(rest, "/")
	if slashIdx < 0 {
		return observer, ""
	}
	return observer, strings.TrimSpace(rest[slashIdx+1:])
}

// classifyResolution examines comments to determine what action to learn.
func classifyResolution(notes []gitlab.Note) (action, reason string) {
	for i := len(notes) - 1; i >= 0; i-- {
		body := strings.ToLower(notes[i].Body)
		if strings.Contains(body, "expected") || strings.Contains(body, "false alarm") || strings.Contains(body, "not a bug") || strings.Contains(body, "transient") {
			return "suppress", "closed as expected/transient behavior"
		}
		if strings.Contains(body, "fixed") || strings.Contains(body, "deployed") || strings.Contains(body, "patched") {
			return "annotate", "fixed with code change — monitor for regression"
		}
		if strings.Contains(body, "resolved itself") || strings.Contains(body, "auto-recovered") {
			return "suppress", "self-resolving condition"
		}
	}
	return "suppress", "issue closed — assumed transient"
}

// makeProbeSignal creates a minimal signal for pattern matching checks.
func makeProbeSignal(source, service, name string) observer.Signal {
	return observer.Signal{Source: source, Service: service, Name: name}
}
