package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

func cmdRecon(configPath string) {
	fs := flag.NewFlagSet("recon", flag.ExitOnError)
	watch := fs.Bool("watch", false, "Continuous recon (re-run every sweep_interval)")
	fs.Parse(os.Args[2:])

	cfg := loadConfig(configPath)
	observers := buildObservers(cfg)

	if len(observers) == 0 {
		fmt.Fprintln(os.Stderr, "no observers configured — run 'neo init' to set up neo.yaml")
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if *watch {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			<-sigCh
			cancel()
		}()

		fmt.Printf("[neo] recon watch mode — every %ds, Ctrl-C to stop\n", cfg.Agent.SweepInterval)
		for {
			runRecon(ctx, observers)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(cfg.Agent.SweepInterval) * time.Second):
			}
		}
	}

	runRecon(ctx, observers)
}

func runRecon(ctx context.Context, observers []observer.Observer) {
	start := time.Now()
	var totalSignals int
	var criticals, warnings int

	fmt.Printf("\n[neo] recon sweep at %s\n", start.Format("15:04:05"))
	fmt.Println(strings.Repeat("─", 60))

	for _, obs := range observers {
		signals, err := obs.Observe(ctx)
		if err != nil {
			fmt.Printf("  ✗ %s: %v\n", obs.Name(), err)
			continue
		}
		totalSignals += len(signals)

		for _, sig := range signals {
			switch sig.Severity {
			case observer.SeverityCritical:
				criticals++
				fmt.Printf("  🔴 [%s] %s/%s: %s\n", sig.Source, sig.Service, sig.Name, sig.Message)
			case observer.SeverityWarn:
				warnings++
				fmt.Printf("  🟡 [%s] %s/%s: %s\n", sig.Source, sig.Service, sig.Name, sig.Message)
			default:
				fmt.Printf("  ⚪ [%s] %s/%s: %s\n", sig.Source, sig.Service, sig.Name, sig.Message)
			}
		}

		if len(signals) == 0 {
			fmt.Printf("  ✓ %s: clear\n", obs.Name())
		}
	}

	elapsed := time.Since(start)
	fmt.Println(strings.Repeat("─", 60))
	fmt.Printf("[neo] %d signals (%d critical, %d warn) from %d observers in %v\n",
		totalSignals, criticals, warnings, len(observers), elapsed.Round(time.Millisecond))
}
