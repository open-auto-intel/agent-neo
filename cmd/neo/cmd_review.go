package main

import (
	"fmt"
)

func cmdReview(configPath string) {
	cfg := loadConfig(configPath)
	_ = cfg

	fmt.Println("[neo] reviewing open PRs/MRs...")
	// TODO: wire T3 review — list open MRs/PRs with neo labels, run Opus review
	fmt.Println("[neo] review requires Claude Code (Opus) — ensure claude is installed and tier3 is enabled")
}
