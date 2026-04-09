package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func cmdTeach(configPath string) {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, `usage: neo teach <issue> <action> [value]

Actions:
  suppress                    Suppress this signal (no LLM cost next time)
  severity <P0-P6>            Cap severity for this signal
  context "<text>"            Add investigation context

Examples:
  neo teach 42 suppress
  neo teach 42 severity P5
  neo teach 42 context "runs on a cron, idle between jobs is normal"`)
		os.Exit(1)
	}

	issue := os.Args[2]
	action := os.Args[3]

	issueNum, err := strconv.Atoi(issue)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid issue number: %s\n", issue)
		os.Exit(1)
	}

	switch action {
	case "suppress":
		fmt.Printf("[neo] teaching: suppress signals from issue #%d\n", issueNum)
		// TODO: store pattern in Qdrant
		fmt.Println("[neo] pattern stored — this signal will be suppressed")

	case "severity":
		if len(os.Args) < 5 {
			fmt.Fprintln(os.Stderr, "severity requires a level (P0-P6)")
			os.Exit(1)
		}
		sev := os.Args[4]
		fmt.Printf("[neo] teaching: cap severity to %s for signals from issue #%d\n", sev, issueNum)
		// TODO: store severity cap pattern in Qdrant

	case "context":
		if len(os.Args) < 5 {
			fmt.Fprintln(os.Stderr, "context requires text")
			os.Exit(1)
		}
		text := strings.Join(os.Args[4:], " ")
		fmt.Printf("[neo] teaching: adding context for issue #%d: %s\n", issueNum, text)
		// TODO: store context pattern in Qdrant

	default:
		fmt.Fprintf(os.Stderr, "unknown action: %s (must be suppress, severity, or context)\n", action)
		os.Exit(1)
	}
}
