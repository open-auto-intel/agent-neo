// Package coordinator runs the main event loop.
// It orchestrates observers, diagnosis, and actions through the full pipeline:
// observe → diagnose → dedup → file issue → safety gate → fix → test → review → MR → verify
package coordinator

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/swizzley/langchaingo/llms"

	neoapi "github.com/open-auto-intel/agent-neo/api"
	codeclaudeagent "github.com/open-auto-intel/agent-neo/internal/action/code/claude"
	"github.com/open-auto-intel/agent-neo/internal/action/issues/gitlab"
	"github.com/open-auto-intel/agent-neo/internal/dedup"
	"github.com/open-auto-intel/agent-neo/internal/diagnosis"
	"github.com/open-auto-intel/agent-neo/internal/diagnosis/neomd"

	neometrics "github.com/open-auto-intel/agent-neo/internal/metrics"
	"github.com/open-auto-intel/agent-neo/internal/patterns"
	"github.com/open-auto-intel/agent-neo/internal/observer"
	"github.com/open-auto-intel/agent-neo/internal/skills"
	statemysql "github.com/open-auto-intel/agent-neo/internal/state/mysql"
)

// Coordinator is the main event loop.
type Coordinator struct {
	observers   []observer.Observer
	diagnoser   diagnosis.Diagnoser
	issues      *gitlab.IssueTracker
	codeAgent   *codeclaudeagent.CodeAgent
	neoMDs      []*neomd.NeoMD
	serviceDirs []string
	repoRoot    string

	// Git identity for Neo's commits/pushes
	gitSSHCommand string
	gitConfigFile string

	// Persistent state store (legacy dedup)
	stateStore *statemysql.Store

	// Semantic dedup via Qdrant embeddings
	semanticDedup *dedup.SemanticDedup

	// Metrics pusher
	metrics *neometrics.Pusher

	// Operating mode — autonomy levels:
	// 0=observe, 1=report, 2=investigate, 3=propose, 4=autonomous
	autonomyLevel int
	noop          bool // derived: true when autonomyLevel < 3 (backward compat)
	sweepInterval int  // seconds between sweeps

	// RAG re-index callback — called on startup and after NEO.md edits
	reindexFn func(ctx context.Context, root string) error

	// Comment interaction — LLM + skills for responding to GitLab comments
	commentLLM     llms.Model
	commentSkills  *skills.Registry
	gitlabUsername string         // Neo's GitLab username — filter own comments
	lastSeenNote   map[string]int // "projectID:issueIID" → last processed note ID

	// Tier 2 — deep investigation + code fix via Ollama
	tier2LLM      llms.Model
	tier2Skills   *skills.Registry
	tier2Enabled  bool
	tier2Interval int
	tier2MaxIter  int

	// Tier 3 — Claude Code review + escalation
	tier3Enabled   bool
	tier3Interval  int
	tier3MaxBudget float64 // USD per investigation
	autoMerge      bool    // T3 auto-merges approved MRs
	claudeIssues   *gitlab.IssueTracker // Claude's GitLab account for T3 comments (nil = use Neo's)

	// Operational context loaded at startup
	projectState string // tools/project-state.md contents

	// Pattern library — self-learning rules engine
	patternLib *patterns.Library

	// Training data collection
	trainingStore *dedup.TrainingStore

	// Signal diffing — track previous sweep to only investigate changes
	prevSignals map[SignalFingerprint]float64

	startAt      time.Time
	mu           sync.RWMutex
	paused       bool
	tierActive   bool   // true while any tier is running — prevents overlap
	activeTier   string // "t1", "t2", "t3", or ""
	seenHashes   map[string]time.Time // dedup: incident hash → first seen
	sweepCount   int64
	lastSweep    time.Time
	incidentOpen int
	incidentTotal int64
}

// New creates a coordinator with the given providers.
func New(
	observers []observer.Observer,
	diagnoser diagnosis.Diagnoser,
	issues *gitlab.IssueTracker,
	codeAgent *codeclaudeagent.CodeAgent,
	stateStore *statemysql.Store,
	semanticDedup *dedup.SemanticDedup,
	metrics *neometrics.Pusher,
	serviceDirs []string,
	repoRoot string,
	gitSSHCommand string,
	gitConfigFile string,
	autonomyLevel int,
	noop bool,
	sweepInterval int,
	reindexFn func(ctx context.Context, root string) error,
	commentLLM llms.Model,
	commentSkills *skills.Registry,
	gitlabUsername string,
	tier2LLM llms.Model,
	tier2Skills *skills.Registry,
	tier2Enabled bool,
	tier2Interval int,
	tier2MaxIter int,
	tier3Enabled bool,
	tier3Interval int,
	tier3MaxBudget float64,
	autoMerge bool,
	patternLib *patterns.Library,
	trainingStore *dedup.TrainingStore,
) *Coordinator {
	return &Coordinator{
		observers:      observers,
		diagnoser:      diagnoser,
		issues:         issues,
		codeAgent:      codeAgent,
		stateStore:     stateStore,
		semanticDedup:  semanticDedup,
		metrics:        metrics,
		serviceDirs:    serviceDirs,
		repoRoot:       repoRoot,
		gitSSHCommand:  gitSSHCommand,
		gitConfigFile:  gitConfigFile,
		autonomyLevel:  autonomyLevel,
		noop:           noop,
		sweepInterval:  sweepInterval,
		reindexFn:      reindexFn,
		commentLLM:     commentLLM,
		commentSkills:  commentSkills,
		gitlabUsername: gitlabUsername,
		lastSeenNote:   make(map[string]int),
		tier2LLM:       tier2LLM,
		tier2Skills:    tier2Skills,
		tier2Enabled:   tier2Enabled,
		tier2Interval:  tier2Interval,
		tier2MaxIter:   tier2MaxIter,
		tier3Enabled:   tier3Enabled,
		tier3Interval:  tier3Interval,
		tier3MaxBudget: tier3MaxBudget,
		autoMerge:      autoMerge,
		patternLib:     patternLib,
		trainingStore:  trainingStore,
		prevSignals:    make(map[SignalFingerprint]float64),
		startAt:        time.Now(),
		seenHashes:     make(map[string]time.Time),
	}
}

// Init performs one-time initialization: loads NEO.md files, patterns, project-state.
// Called automatically by Run(), but can be called separately for ad-hoc sweeps.
func (c *Coordinator) Init(ctx context.Context) {
	// Load NEO.md files
	neos, err := neomd.Discover(c.serviceDirs)
	if err != nil {
		log.Printf("WARN coordinator => discover NEO.md: %v", err)
	}
	c.neoMDs = neos
	log.Printf("[neo] loaded %d NEO.md files", len(neos))
	for _, n := range neos {
		log.Printf("[neo]   %s: goal=%q", n.Service, truncate(n.Goal, 80))
	}

	// Load pattern library from NEO.md files
	if c.patternLib != nil {
		if err := c.patternLib.LoadFromNeoMDs(neos); err != nil {
			log.Printf("WARN coordinator => load patterns: %v", err)
		}
		if c.patternLib.Count() == 0 {
			log.Printf("[neo] no patterns found in NEO.md files — running migration from known conditions")
			patterns.MigrateKnownConditions(neos)
			c.patternLib.LoadFromNeoMDs(neos)
		}
	}

	// Load project-state.md for operational context (used by T3 prompts)
	psPath := filepath.Join(c.repoRoot, "tools", "project-state.md")
	if data, err := os.ReadFile(psPath); err == nil {
		c.projectState = string(data)
		log.Printf("[neo] loaded project-state.md (%d bytes)", len(data))
	} else {
		log.Printf("WARN coordinator => project-state.md: %v", err)
	}

	// Re-index knowledge base on startup
	c.reindex(ctx)
}

// RunSweepT1 runs a single T1 observation+diagnosis cycle (ad-hoc).
func (c *Coordinator) RunSweepT1(ctx context.Context) {
	c.sweep(ctx)
}

// RunSweepT2 runs a single T2 deep investigation cycle (ad-hoc).
func (c *Coordinator) RunSweepT2(ctx context.Context) {
	c.tier2Sweep(ctx)
}

// RunSweepT3 runs a single T3 Claude investigation cycle (ad-hoc).
func (c *Coordinator) RunSweepT3(ctx context.Context) {
	c.tier3Sweep(ctx)
}

// Run starts the main event loop. Blocks until ctx is cancelled.
func (c *Coordinator) Run(ctx context.Context) {
	c.Init(ctx)

	// Hydrate dedup map from persistent state store
	if c.stateStore != nil {
		recent, err := c.stateStore.LoadRecentOpen(ctx)
		if err != nil {
			log.Printf("WARN coordinator => hydrate dedup: %v", err)
		} else {
			c.mu.Lock()
			for _, r := range recent {
				hash := incidentHash2(r.Service, r.Category)
				c.seenHashes[hash] = r.CreatedAt
			}
			c.mu.Unlock()
			log.Printf("[neo] hydrated dedup map from state store: %d open incidents", len(recent))
		}
	}

	// Check observer health
	for _, obs := range c.observers {
		if obs.Healthy(ctx) {
			log.Printf("[neo] observer %s: healthy", obs.Name())
		} else {
			log.Printf("WARN coordinator => observer %s: unhealthy", obs.Name())
		}
	}

	levelNames := []string{"observe", "report", "investigate", "propose", "autonomous", "deploy"}
	mode := "full"
	if c.autonomyLevel < len(levelNames) {
		mode = fmt.Sprintf("level %d (%s)", c.autonomyLevel, levelNames[c.autonomyLevel])
	}
	if c.paused {
		mode = "PAUSED (observe only)"
	}
	commentMode := "disabled"
	if c.commentLLM != nil && c.commentSkills != nil {
		commentMode = "enabled"
	}

	if c.tier2Enabled {
		log.Printf("[neo] tier2: enabled (every :%02d min, model=ollama, maxIter=%d)", c.tier2Interval/60, c.tier2MaxIter)
	}
	if c.tier3Enabled {
		log.Printf("[neo] tier3: enabled (every :%02d min, claude)", c.tier3Interval/60)
	}

	log.Printf("[neo] coordinator started (observers=%d, services=%d, neoMDs=%d, mode=%s, comments=%s, t2=%v, t3=%v)",
		len(c.observers), len(c.serviceDirs), len(c.neoMDs), mode, commentMode, c.tier2Enabled, c.tier3Enabled)

	// Wall-clock aligned schedule — tiers fire at fixed minutes, not offset from start.
	// T1: every 5 min (:00, :05, :10, ..., :55)
	// T2: every tier2Interval seconds aligned to wall clock (default 15 min → :00, :15, :30, :45)
	// T3: every tier3Interval seconds aligned to wall clock (default 60 min → :00)
	// Comments: every minute
	// Dedup cleanup: :00 and :30
	// Dedup sync: :00, :10, :20, :30, :40, :50
	// Metrics: every 15 seconds

	// Initial T1 sweep immediately on startup
	c.setActiveTier("t1")
	c.sweep(ctx)
	c.clearActiveTier()

	// Single tick drives the whole schedule — check wall clock every 15 seconds
	clockTicker := time.NewTicker(15 * time.Second)
	defer clockTicker.Stop()

	// Track which minute we last fired each tier to avoid double-fires
	var lastT1Min, lastT2Min, lastT3Min int = -1, -1, -1
	var lastCommentMin, lastDedupCleanMin, lastDedupSyncMin int = -1, -1, -1

	for {
		select {
		case <-ctx.Done():
			log.Printf("[neo] coordinator shutting down")
			return
		case now := <-clockTicker.C:
			min := now.Minute()
			sec := now.Second()

			// Metrics heartbeat — every tick (15s)
			if c.metrics != nil {
				c.mu.RLock()
				c.metrics.PushState(c.incidentOpen, c.sweepCount, c.paused)
				c.mu.RUnlock()
			}

			if c.isPaused() {
				continue
			}

			// Comments — every minute, lightweight, runs even during tier work
			if min != lastCommentMin {
				lastCommentMin = min
				c.checkComments(ctx)
			}

			// Dedup cleanup — :00 and :30
			if (min == 0 || min == 30) && min != lastDedupCleanMin {
				lastDedupCleanMin = min
				c.cleanupDedup()
			}

			// Dedup sync — every 10 min (:00, :10, :20, :30, :40, :50)
			if min%10 == 0 && min != lastDedupSyncMin {
				lastDedupSyncMin = min
				c.syncClosuresWithLearning(ctx)
			}

			// Only fire tiers in the first 30 seconds of each minute to avoid
			// firing on the same minute from two different 15s ticks
			if sec >= 30 {
				continue
			}

			if c.isTierActive() {
				continue
			}

			// T2 — wall-clock aligned to tier2Interval (default: every 15 min → :00, :15, :30, :45)
			t2Mins := c.tier2Interval / 60
			if t2Mins <= 0 {
				t2Mins = 15
			}
			if c.tier2Enabled && min%t2Mins == 0 && min != lastT2Min {
				lastT2Min = min
				c.setActiveTier("t2")
				c.tier2Sweep(ctx)
				c.clearActiveTier()
				continue // don't stack T1 on same tick
			}

			// T3 — wall-clock aligned to tier3Interval (default: every 60 min → :00)
			t3Mins := c.tier3Interval / 60
			if t3Mins <= 0 {
				t3Mins = 60
			}
			if c.tier3Enabled && min%t3Mins == 0 && min != lastT3Min {
				lastT3Min = min
				c.setActiveTier("t3")
				c.tier3Sweep(ctx)
				c.clearActiveTier()
				continue
			}

			// T1 — every 5 minutes (:00, :05, :10, ..., :55)
			if min%5 == 0 && min != lastT1Min {
				lastT1Min = min
				c.setActiveTier("t1")
				c.sweep(ctx)
				c.clearActiveTier()
			}
		}
	}
}

// sweep runs one full observation + diagnosis cycle.
func (c *Coordinator) sweep(ctx context.Context) {

	start := time.Now()

	// Collect signals from all healthy observers
	var allSignals []observer.Signal
	for _, obs := range c.observers {
		if !obs.Healthy(ctx) {
			log.Printf("WARN coordinator => sweep: observer %s unhealthy, skipping", obs.Name())
			continue
		}
		signals, err := obs.Observe(ctx)
		if err != nil {
			log.Printf("WARN coordinator => sweep: observer %s: %v", obs.Name(), err)
			continue
		}
		if len(signals) > 0 {
			log.Printf("[neo] observer %s: %d signals", obs.Name(), len(signals))
			for _, s := range signals {
				log.Printf("[neo]   [%s] %s/%s: %s (value=%.2f, severity=%s)",
					s.Source, s.Service, s.Name, s.Message, s.Value, s.Severity)
			}
		}
		allSignals = append(allSignals, signals...)
	}

	// Layer 0: Signal alias normalization — collapse Grafana/Prometheus duplicates
	allSignals = normalizeSignalAliases(allSignals)

	// Layer 1: Pattern library (runtime-updatable, self-learning)
	if c.patternLib != nil && c.patternLib.Count() > 0 {
		allSignals = c.patternLib.Apply(allSignals)
	}

	// Layer 2: Signal diffing — only investigate novel/changed signals
	totalCollected := len(allSignals)
	allSignals = c.diffSignals(allSignals)

	c.mu.Lock()
	c.sweepCount++
	c.lastSweep = time.Now()
	c.mu.Unlock()

	if len(allSignals) == 0 {
		log.Printf("[neo] sweep #%d: no signals (%d collected, all unchanged) (%v)",
			c.sweepCount, totalCollected, time.Since(start).Round(time.Millisecond))
		c.pushMetrics("idle", totalCollected, 0, time.Since(start))
		return
	}

	log.Printf("[neo] sweep #%d: %d novel signals (from %d collected), sending to diagnoser",
		c.sweepCount, len(allSignals), totalCollected)

	// Layer 3: Check training data for similar past investigations
	if c.trainingStore != nil {
		for i, s := range allSignals {
			query := fmt.Sprintf("service:%s signal:%s %s", s.Service, s.Name, s.Message)
			past, err := c.trainingStore.SearchSimilar(ctx, query, 1)
			if err == nil && len(past) > 0 && past[0].Outcome == "suppress" {
				// Past investigation said suppress — skip this signal
				if allSignals[i].Labels == nil {
					allSignals[i].Labels = make(map[string]string)
				}
				allSignals[i].Labels["past_outcome"] = "suppress"
				allSignals[i].Severity = observer.SeverityInfo
				log.Printf("[neo] training recall: %s/%s matched past suppress outcome", s.Service, s.Name)
			}
		}
	}

	// Diagnose
	incidents, err := c.diagnoser.Diagnose(ctx, allSignals)
	if err != nil {
		log.Printf("ERROR coordinator => diagnose: %v", err)
		c.pushMetrics("error", len(allSignals), 0, time.Since(start))
		return
	}

	log.Printf("[neo] sweep #%d: %d signals → %d incidents (%v)",
		c.sweepCount, len(allSignals), len(incidents), time.Since(start).Round(time.Millisecond))

	// Process each incident through the pipeline
	for _, inc := range incidents {
		c.handleIncident(ctx, inc)
	}

	elapsed := time.Since(start)
	c.pushMetrics("full", len(allSignals), len(incidents), elapsed)
	if c.stateStore != nil {
		c.stateStore.RecordSweep(ctx, "full", len(allSignals), len(incidents), elapsed)
	}
}

// handleIncident processes a single incident through the full pipeline.
func (c *Coordinator) handleIncident(ctx context.Context, inc diagnosis.Incident) {
	// Normalize LLM-generated service name to canonical form
	inc.Service = normalizeService(inc.Service)

	// === SEMANTIC DEDUP: embed incident, compare against previously filed issues ===
	signalName := inc.Category
	if len(inc.Signals) > 0 {
		signalName = inc.Signals[0].Name
	}

	if c.semanticDedup != nil {
		isDup, matchIID, score := c.semanticDedup.IsDuplicate(ctx, inc.Service, signalName, inc.RootCause)
		if isDup {
			log.Printf("[neo] dedup: semantic match (%.3f) for %s/%s → existing issue #%d",
				score, inc.Service, signalName, matchIID)
			return
		}
	}

	// === No duplicate found — validate and file ===

	// Deterministic severity override — replace LLM severity with observer-based mapping
	if len(inc.Signals) > 0 {
		patternCap := ""
		if p, ok := c.patternLib.Match(inc.Signals[0]); ok {
			patternCap = p.SeverityCap
		}
		detSev := patterns.DetermineSeverity(inc.Signals[0], patternCap)
		if string(inc.Severity) != detSev {
			log.Printf("[neo] severity override: LLM said %s, deterministic says %s for %s/%s",
				inc.Severity, detSev, inc.Service, signalName)
			inc.Severity = diagnosis.Priority(detSev)
		}
	}

	// Evidence validation — catch hallucinations before filing
	if contradiction := validateDiagnosis(inc.RootCause, inc.ToolTranscript); contradiction != "" {
		log.Printf("[neo] CONTRADICTION detected for %s/%s: %s — dropping incident",
			inc.Service, signalName, contradiction)
		return
	}

	c.mu.Lock()
	c.incidentTotal++
	c.incidentOpen++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.incidentOpen--
		c.mu.Unlock()
	}()

	log.Printf("[neo] incident: [%s] %s/%s: %s (confidence=%.2f, novel=%v, gate=%s)",
		inc.Severity, inc.Service, inc.Category, inc.RootCause, inc.Confidence, inc.Novel, inc.SafetyGate)

	// Step 2: Novel + low confidence → file issue, no remediation
	if inc.Novel && inc.Confidence < 0.7 {
		log.Printf("[neo] novel incident with low confidence — filing issue, no remediation")
		c.fileIssue(ctx, inc, "")
		return
	}

	// Step 3: File issue
	issueURL := c.fileIssue(ctx, inc, "")

	// Autonomy gate: levels 0-2 stop after issue filing (no code changes)
	// Level 3+ can create branches, write code, create MRs
	if c.autonomyLevel < 3 {
		log.Printf("[neo] autonomy level %d — issue filed, code changes gated", c.autonomyLevel)
		// In noop, Neo can still close issues that have been fixed
		// by verifying the detection mechanism no longer fires
		return
	}

	// Step 5: Safety gate — only autonomous incidents get auto-remediation
	if inc.SafetyGate == diagnosis.HumanRequired {
		log.Printf("[neo] human approval required for %s — stopping at issue", inc.Service)
		return
	}

	// Step 6: If remediation suggests a code change and we have a code agent, attempt fix
	if c.codeAgent != nil && inc.Remediation != "" && looksLikeCodeFix(inc.Remediation) {
		c.attemptCodeFix(ctx, inc, issueURL)
	}
}

// attemptCodeFix runs the full branch → fix → test → review → MR pipeline.
func (c *Coordinator) attemptCodeFix(ctx context.Context, inc diagnosis.Incident, issueURL string) {
	serviceDir := c.findServiceDir(inc.Service)
	if serviceDir == "" {
		log.Printf("WARN coordinator => no service dir found for %s", inc.Service)
		return
	}

	// Find NEO.md for context
	var neoContext string
	for _, n := range c.neoMDs {
		if n.Service == inc.Service {
			neoContext = n.Raw
			break
		}
	}

	// Build fix prompt
	prompt := fmt.Sprintf(`You are fixing a bug in the %s service of your infrastructure.

NEO.md (service rules):
%s

Issue: %s
Root cause: %s
Proposed remediation: %s

Signals:
%s

Make the minimal change to fix this issue. Follow existing Go conventions.
Do not modify files outside this service directory.
Run tests after making changes.`, inc.Service, neoContext, inc.RootCause, inc.RootCause, inc.Remediation, formatSignals(inc.Signals))

	log.Printf("[neo] attempting code fix for %s", inc.Service)

	// Create branch — single atomic git command
	branchName := fmt.Sprintf("neo/%d-%s", c.incidentTotal, slugify(inc.RootCause))
	if err := c.gitCmd(c.repoRoot, "checkout", "-b", branchName); err != nil {
		log.Printf("ERROR coordinator => git checkout -b: %v", err)
		return
	}
	// Ensure we return to master when done
	defer c.gitCmd(c.repoRoot, "checkout", "master")

	// Invoke Claude Code for the fix
	result, err := c.codeAgent.Fix(ctx, serviceDir, prompt)
	if err != nil || !result.Success {
		log.Printf("ERROR coordinator => code fix failed: %v (result: %s)", err, result.Message)
		if c.issues != nil {
			c.issues.CommentOnIssue(ctx, int(c.incidentTotal), "Code fix attempt failed: "+result.Message)
		}
		c.gitCmd(c.repoRoot, "checkout", "master")
		c.gitCmd(c.repoRoot, "branch", "-D", branchName)
		return
	}

	// Run tests — single atomic command
	log.Printf("[neo] running tests for %s", inc.Service)
	testCmd := exec.CommandContext(ctx, "go", "test", "-mod=vendor", "./...")
	testCmd.Dir = serviceDir
	testOutput, testErr := testCmd.CombinedOutput()
	if testErr != nil {
		log.Printf("ERROR coordinator => tests failed: %v\n%s", testErr, truncate(string(testOutput), 500))
		if c.issues != nil {
			c.issues.CommentOnIssue(ctx, int(c.incidentTotal),
				"Tests failed after code fix:\n```\n"+truncate(string(testOutput), 1000)+"\n```")
		}
		c.gitCmd(c.repoRoot, "checkout", "master")
		c.gitCmd(c.repoRoot, "branch", "-D", branchName)
		return
	}
	log.Printf("[neo] tests passed for %s", inc.Service)

	// Stage and commit — atomic commands, no compound
	c.gitCmd(serviceDir, "add", "-A")
	c.gitCmd(serviceDir, "commit", "-m", fmt.Sprintf("fix: %s\n\nCloses neo-agent issue.\nCo-Authored-By: neo-agent <agent-neo@localhost>", inc.RootCause))

	// Push branch
	if err := c.gitCmd(c.repoRoot, "push", "origin", branchName); err != nil {
		log.Printf("ERROR coordinator => git push: %v", err)
		return
	}

	// Review with opus
	if c.codeAgent != nil {
		diffCmd := exec.CommandContext(ctx, "git", "diff", "master..."+branchName)
		diffCmd.Dir = c.repoRoot
		diffOutput, _ := diffCmd.CombinedOutput()

		approved, feedback, _ := c.codeAgent.Review(ctx, string(diffOutput), inc.RootCause)
		if !approved {
			log.Printf("[neo] opus review rejected: %s", feedback)
			if c.issues != nil {
				c.issues.CommentOnIssue(ctx, int(c.incidentTotal),
					"Opus review rejected the fix:\n"+feedback)
			}
			// Don't create MR — leave branch for human review
			return
		}
		log.Printf("[neo] opus review approved: %s", feedback)
	}

	// Create MR
	if c.issues != nil {
		title := fmt.Sprintf("Fix: %s — %s", inc.Service, truncate(inc.RootCause, 60))
		body := fmt.Sprintf("## Root Cause\n%s\n\n## Remediation\n%s\n\n## Review\nReviewed by Claude Code opus.\n\n## Safety Gate\n%s",
			inc.RootCause, inc.Remediation, inc.SafetyGate)

		mrIID, mrURL, err := c.issues.CreateMR(ctx, title, body, branchName, "master",
			[]string{"neo-agent", "auto-fix", inc.Service, string(inc.Severity)})
		if err != nil {
			log.Printf("ERROR coordinator => create MR: %v", err)
			return
		}

		log.Printf("[neo] MR created: #%d %s", mrIID, mrURL)
	}
}

// fileIssue creates a GitLab issue for the incident.
func (c *Coordinator) fileIssue(ctx context.Context, inc diagnosis.Incident, extra string) string {
	if c.issues == nil {
		return ""
	}

	// Deterministic title: [NEO-{severity}]:{observer} {service}/{signal_name}
	// Observer and signal name come from the observer layer (stable), not the LLM (unstable).
	observer := "unknown"
	signalName := inc.Category
	if len(inc.Signals) > 0 {
		observer = inc.Signals[0].Source
		signalName = inc.Signals[0].Name
	}
	title := fmt.Sprintf("[NEO-%s]:%s %s/%s", inc.Severity, observer, inc.Service, signalName)
	body := formatIncidentBody(inc)
	if extra != "" {
		body += "\n\n" + extra
	}
	labels := []string{"neo-agent", inc.Service, string(inc.Severity), inc.Category}

	issueID, url, err := c.issues.CreateIssue(ctx, title, body, labels, string(inc.Severity))
	if err != nil {
		log.Printf("ERROR coordinator => createIssue: %v", err)
		return ""
	}

	log.Printf("[neo] filed issue #%d: %s", issueID, url)

	// Derive stable signal name for dedup
	fileSignalName := inc.Category
	if len(inc.Signals) > 0 {
		fileSignalName = inc.Signals[0].Name
	}

	// Record in semantic dedup store
	if c.semanticDedup != nil {
		c.semanticDedup.RecordIssue(ctx, inc.Service, fileSignalName, inc.RootCause, issueID)
	}

	// Persist to state store (legacy — kept for incident history)
	storeCategory := fileSignalName
	if c.stateStore != nil {
		_, dbErr := c.stateStore.RecordIncident(ctx,
			string(inc.Severity), storeCategory, inc.Service,
			inc.RootCause, inc.Remediation, string(inc.SafetyGate),
			inc.Confidence, inc.Signals, issueID)
		if dbErr != nil {
			log.Printf("WARN coordinator => record incident: %v", dbErr)
		}
	}

	// Record training data for future fine-tuning
	if c.trainingStore != nil {
		var transcript string
		for _, tc := range inc.ToolTranscript {
			transcript += fmt.Sprintf("%s(%s): %s\n", tc.Tool, tc.Args, tc.Result)
		}
		c.trainingStore.Record(ctx, dedup.TrainingPoint{
			Type:           "investigation",
			IssueIID:       issueID,
			Service:        inc.Service,
			SignalName:     fileSignalName,
			Severity:       string(inc.Severity),
			Context:        inc.RootCause,
			ToolTranscript: transcript,
			Outcome:        "filed",
		})
	}

	return url
}

// --- Dedup ---

// normalizeService extracts the core service name from LLM-generated variations.
// "my-host (backup server)" → "my-host"
// "my-service (worker-2)" → "my-service"
// "my-host-raid" → "my-host" (first word before dash if not a known service)
func normalizeService(service string) string {
	s := strings.TrimSpace(strings.ToLower(service))

	// Strip parenthetical suffixes: "my-host (backup server)" → "my-host"
	if idx := strings.Index(s, "("); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	// Strip colon suffixes: "my-host:" → "my-host"
	if idx := strings.Index(s, ":"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	// Strip slash suffixes: "my-service/worker-2" → "my-service"
	if idx := strings.Index(s, "/"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}

	// Known canonical service names
	known := []string{
		// Service names loaded from configuration
		
		
		// Host names loaded from configuration
		
	}
	for _, k := range known {
		if s == k {
			return s
		}
	}

	// Try prefix match: "my-host-raid" → "my-host" if "my-host" is known
	for _, k := range known {
		if strings.HasPrefix(s, k) {
			return k
		}
	}

	return s
}

// normalizeKey produces a dedup key from service + category only.
// Drops root_cause (LLM-generated, varies between runs).
func normalizeKey(service, category string) string {
	s := normalizeService(service) + "|" + strings.ToLower(category)
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '|' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func incidentHash(inc diagnosis.Incident) string {
	// Use signal name (stable, deterministic) instead of LLM-generated category (unstable)
	signalName := inc.Category
	if len(inc.Signals) > 0 {
		signalName = inc.Signals[0].Name
	}
	return incidentHash2(inc.Service, signalName)
}

func incidentHash2(service, category string) string {
	data := normalizeKey(service, category)
	h := sha256.Sum256([]byte(data))
	return fmt.Sprintf("%x", h[:8])
}

// matchesIncident checks if a GitLab issue was filed by neo for the same service AND
// the same (or similar) root cause. Different problems for the same service get separate issues.
func matchesIncident(title, service, rootCause string) bool {
	lower := strings.ToLower(title)
	svc := normalizeService(service)

	// Must be a neo-filed issue
	if !strings.Contains(lower, "[neo-p") {
		return false
	}
	// Must be for the same service
	if !strings.Contains(lower, svc+":") && !strings.Contains(lower, svc+" ") && !strings.Contains(lower, svc+"(") {
		return false
	}

	// Extract the root cause portion from the title (after "service: ")
	titleRootCause := ""
	if idx := strings.Index(lower, svc+":"); idx >= 0 {
		titleRootCause = strings.TrimSpace(lower[idx+len(svc)+1:])
	} else if idx := strings.Index(lower, svc+" "); idx >= 0 {
		titleRootCause = strings.TrimSpace(lower[idx+len(svc)+1:])
	}

	// Check if significant keywords from the new root cause appear in the existing title.
	// This prevents "error rate spike" from blocking "negative Sharpe soaking profile".
	rcLower := strings.ToLower(rootCause)
	keywords := extractKeywords(rcLower)
	if len(keywords) == 0 {
		return true // no keywords to compare, fall back to service-only match
	}

	matches := 0
	for _, kw := range keywords {
		if strings.Contains(titleRootCause, kw) {
			matches++
		}
	}

	// Require at least 30% keyword overlap to consider it the same issue
	return float64(matches)/float64(len(keywords)) >= 0.3
}

// extractKeywords pulls significant words (>3 chars, not stopwords) from a root cause string.
func extractKeywords(text string) []string {
	stopwords := map[string]bool{
		"the": true, "and": true, "for": true, "are": true, "has": true, "have": true,
		"that": true, "this": true, "with": true, "from": true, "which": true, "been": true,
		"could": true, "would": true, "should": true, "will": true, "may": true, "might": true,
		"into": true, "their": true, "than": true, "also": true, "some": true, "more": true,
		"lead": true, "causing": true, "affect": true, "affecting": true, "leads": true,
	}
	var keywords []string
	for _, word := range strings.Fields(text) {
		w := strings.Trim(word, ".,;:!?()[]\"'")
		if len(w) > 3 && !stopwords[w] {
			keywords = append(keywords, w)
		}
	}
	return keywords
}

func (c *Coordinator) isDuplicate(hash string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, exists := c.seenHashes[hash]
	return exists
}

func (c *Coordinator) markSeen(hash string) {
	c.mu.Lock()
	c.seenHashes[hash] = time.Now()
	c.mu.Unlock()
}

func (c *Coordinator) cleanupDedup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	cutoff := time.Now().Add(-1 * time.Hour)
	for k, v := range c.seenHashes {
		if v.Before(cutoff) {
			delete(c.seenHashes, k)
		}
	}
}

// syncClosuresWithLearning syncs dedup store with GitLab AND learns from closed issues.
func (c *Coordinator) syncClosuresWithLearning(ctx context.Context) {
	if c.semanticDedup == nil {
		return
	}

	// Before syncing closures, check for newly closed issues to learn from
	if c.patternLib != nil {
		tracked := c.semanticDedup.ListTrackedIssues(ctx)
		for _, ti := range tracked {
			pid := c.issues.ProjectForService(ti.Service)
			issue, err := c.issues.GetIssue(ctx, pid, ti.IssueIID)
			if err != nil {
				continue
			}
			if issue.State == "closed" {
				c.learnFromClosure(ctx, pid, ti.IssueIID, ti.Service, issue.Title)

				// Sync state store — mark incident as closed
				if c.stateStore != nil {
					c.stateStore.CloseIncidentByIssueIID(ctx, ti.IssueIID)
				}

				// Record training data for the closure
				if c.trainingStore != nil {
					c.trainingStore.Record(ctx, dedup.TrainingPoint{
						Type:       "resolution",
						IssueIID:   ti.IssueIID,
						Service:    ti.Service,
						SignalName: extractRootCause(issue.Title),
						Context:    issue.Title + "\n" + issue.Description,
						Outcome:    "closed",
					})
				}
			}
		}
	}

	c.semanticDedup.SyncClosures(ctx)
}

// reindex runs the RAG knowledge base re-index if configured.
func (c *Coordinator) reindex(ctx context.Context) {
	if c.reindexFn == nil {
		return
	}
	go func() {
		indexCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := c.reindexFn(indexCtx, c.repoRoot); err != nil {
			log.Printf("WARN coordinator => reindex: %v", err)
		} else {
			log.Printf("[neo] knowledge base re-indexed")
		}
	}()
}

// --- Metrics ---

func (c *Coordinator) pushMetrics(sweepType string, signals, incidents int, duration time.Duration) {
	if c.metrics == nil {
		return
	}
	c.metrics.PushSweep(sweepType, signals, incidents, duration)
	c.mu.RLock()
	c.metrics.PushState(c.incidentOpen, c.sweepCount, c.paused)
	c.mu.RUnlock()
}

// GetStatus returns the current coordinator state for the API.
func (c *Coordinator) GetStatus() neoapi.Status {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var services []neoapi.ServiceStatus
	for _, obs := range c.observers {
		services = append(services, neoapi.ServiceStatus{
			Name:    obs.Name(),
			Healthy: obs.Healthy(context.Background()),
		})
	}

	uptime := time.Since(c.startAt).Truncate(time.Second).String()

	levelNames := []string{"observe", "report", "investigate", "propose", "autonomous", "deploy"}
	autonomyName := "unknown"
	if c.autonomyLevel < len(levelNames) {
		autonomyName = levelNames[c.autonomyLevel]
	}

	return neoapi.Status{
		Timestamp:      time.Now(),
		Uptime:         uptime,
		AutonomyLevel:  c.autonomyLevel,
		AutonomyName:   autonomyName,
		ObserversUp:    countHealthy(services),
		ObserversTotal: len(services),
		LastSweep:      c.lastSweep,
		SweepCount:     c.sweepCount,
		IncidentsOpen:  c.incidentOpen,
		IncidentsTotal: c.incidentTotal,
		Paused:         c.paused,
		Tier3Enabled:   c.tier3Enabled,
		Services:       services,
	}
}

func countHealthy(svcs []neoapi.ServiceStatus) int {
	n := 0
	for _, s := range svcs {
		if s.Healthy {
			n++
		}
	}
	return n
}

// --- Helpers ---

func (c *Coordinator) isPaused() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.paused
}

func (c *Coordinator) isTierActive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.tierActive
}

func (c *Coordinator) getActiveTier() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeTier
}

func (c *Coordinator) setActiveTier(tier string) {
	c.mu.Lock()
	c.tierActive = true
	c.activeTier = tier
	c.mu.Unlock()
}

func (c *Coordinator) clearActiveTier() {
	c.mu.Lock()
	c.tierActive = false
	c.activeTier = ""
	c.mu.Unlock()
}

// SetClaudeIssues sets a separate GitLab issue tracker authenticated as the claude user.
// T3 investigation comments will be attributed to this account instead of Neo's.
func (c *Coordinator) SetClaudeIssues(issues *gitlab.IssueTracker) {
	c.claudeIssues = issues
}

// tier3Issues returns the issue tracker for T3 comments.
// Uses Claude's GitLab account if configured, otherwise falls back to Neo's.
func (c *Coordinator) tier3Issues() *gitlab.IssueTracker {
	if c.claudeIssues != nil {
		return c.claudeIssues
	}
	return c.issues
}

func (c *Coordinator) Pause() {
	c.mu.Lock()
	c.paused = true
	c.mu.Unlock()
	log.Printf("[neo] PAUSED by kill switch")
}

func (c *Coordinator) findServiceDir(service string) string {
	for _, d := range c.serviceDirs {
		if strings.HasSuffix(d, "/"+service) || strings.HasSuffix(d, "\\"+service) {
			return d
		}
	}
	return ""
}

// gitCmd runs a single atomic git command as agent-neo's identity.
func (c *Coordinator) gitCmd(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(),
		"GIT_SSH_COMMAND="+c.gitSSHCommand,
		"GIT_AUTHOR_NAME=Neo",
		"GIT_AUTHOR_EMAIL=agent-agent-neo@localhost",
		"GIT_COMMITTER_NAME=Neo",
		"GIT_COMMITTER_EMAIL=agent-agent-neo@localhost",
	)
	if c.gitConfigFile != "" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+c.gitConfigFile)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %v (%s)", strings.Join(args, " "), err, truncate(string(output), 200))
	}
	return nil
}

func looksLikeCodeFix(remediation string) bool {
	lower := strings.ToLower(remediation)
	keywords := []string{"fix", "change", "update", "add", "remove", "modify", "refactor", "patch"}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func slugify(s string) string {
	s = strings.ToLower(s)
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, s)
	// Collapse multiple dashes
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func formatSignals(signals []observer.Signal) string {
	var b strings.Builder
	for _, s := range signals {
		b.WriteString(fmt.Sprintf("- [%s] %s/%s: %s (value=%.2f)\n", s.Source, s.Service, s.Name, s.Message, s.Value))
	}
	return b.String()
}

func formatIncidentBody(inc diagnosis.Incident) string {
	body := "## Root Cause\n" + inc.RootCause + "\n\n"
	body += "## Confidence\n" + fmt.Sprintf("%.2f", inc.Confidence) + "\n\n"
	body += "## Proposed Remediation\n" + inc.Remediation + "\n\n"
	body += "## Safety Gate\n" + string(inc.SafetyGate) + "\n\n"
	body += "## Signals\n"
	for _, s := range inc.Signals {
		body += fmt.Sprintf("- [%s] %s: %s (value=%.2f)\n", s.Source, s.Name, s.Message, s.Value)
	}

	// Attach investigation transcript (collapsible)
	if len(inc.ToolTranscript) > 0 {
		body += "\n<details><summary>Investigation Transcript (" + fmt.Sprintf("%d", len(inc.ToolTranscript)) + " tool calls)</summary>\n\n"
		for _, tc := range inc.ToolTranscript {
			body += fmt.Sprintf("**%s**(`%s`)\n```\n%s\n```\n\n", tc.Tool, tc.Args, tc.Result)
		}
		body += "</details>\n"
	}

	return body
}
