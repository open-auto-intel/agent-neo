package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/classify"
	"github.com/open-auto-intel/agent-neo/internal/hunt"
)

func cmdHunt(configPath string) {
	fs := flag.NewFlagSet("hunt", flag.ExitOnError)
	target := fs.String("target", "", "Specific repo/directory to hunt")
	classifyOnly := fs.Bool("classify-only", false, "Run classifier without LLM investigation")
	all := fs.Bool("all", false, "Hunt all repos in queue")
	focus := fs.String("focus", "", "Focus area: memory, cpu, network, filesystem, reliability, performance")
	fs.Parse(os.Args[2:])

	cfg := loadConfig(configPath)
	_ = cfg

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	if *target != "" {
		// Hunt specific target
		dir, _ := filepath.Abs(*target)
		fmt.Printf("[neo] hunting %s", filepath.Base(dir))
		if *focus != "" {
			fmt.Printf(" (focus: %s)", *focus)
		}
		fmt.Println()

		runHunt(ctx, dir, *classifyOnly, *focus)
		return
	}

	// Build queue from config services
	queue := hunt.New()
	for _, svc := range cfg.Services {
		if svc.Dir != "" {
			abs, _ := filepath.Abs(svc.Dir)
			queue.AddTarget(svc.Name, abs, "")
		}
	}

	total, pending, priority := queue.Stats()
	fmt.Printf("[neo] hunt queue: %d repos, %d with new commits, %d priority\n", total, pending, priority)

	if *all {
		// Hunt everything
		for {
			t := queue.Next()
			if t == nil {
				break
			}
			fmt.Printf("\n[neo] hunting %s", t.Name)
			if t.Reason != "" {
				fmt.Printf(" (%s)", t.Reason)
			}
			fmt.Println()

			runHunt(ctx, t.Dir, *classifyOnly, t.Focus)
			queue.Complete(t.Name, t.Dir)
		}
		fmt.Println("\n[neo] hunt complete")
	} else {
		// Hunt next in queue
		t := queue.Next()
		if t == nil {
			fmt.Println("[neo] nothing to hunt — all repos are up to date")
			return
		}
		fmt.Printf("[neo] hunting %s", t.Name)
		if t.Reason != "" {
			fmt.Printf(" (%s)", t.Reason)
		}
		fmt.Println()

		runHunt(ctx, t.Dir, *classifyOnly, t.Focus)
		queue.Complete(t.Name, t.Dir)
	}
}

func runHunt(ctx context.Context, dir string, classifyOnly bool, focus string) {
	classifiers := classify.DefaultClassifiers()
	findings := classify.RunAll(ctx, dir, classifiers)

	// Filter by focus if specified
	if focus != "" {
		focusCategories := map[string][]string{
			"memory":     {"reliability"},
			"cpu":        {"performance"},
			"network":    {"reliability", "security"},
			"filesystem": {"reliability", "maintainability"},
			"reliability": {"reliability"},
			"performance": {"performance"},
			"security":   {"security"},
		}
		if cats, ok := focusCategories[focus]; ok {
			var filtered []classify.Finding
			for _, f := range findings {
				for _, cat := range cats {
					if f.Category == cat {
						filtered = append(filtered, f)
						break
					}
				}
			}
			findings = filtered
		}
	}

	fmt.Print(classify.FormatFindings(findings))

	if classifyOnly || len(findings) == 0 {
		return
	}

	// TODO: send classified findings to T3 (Claude) for deeper analysis + fix proposals
	fmt.Printf("\n[neo] %d findings ready for T3 investigation (requires Claude — use 'neo serve' with bug_hunt.enabled)\n", len(findings))
}
