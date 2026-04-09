package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"
)

func cmdInvestigate(configPath string) {
	fs := flag.NewFlagSet("investigate", flag.ExitOnError)
	all := fs.Bool("all", false, "Investigate all currently firing signals")
	signal := fs.String("signal", "", "JSON signal to investigate")
	fs.Parse(os.Args[2:])

	cfg := loadConfig(configPath)
	_ = cfg

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_ = ctx

	if *all {
		fmt.Println("[neo] investigating all firing signals...")
		// TODO: run observers → collect signals → investigate each via tool-use
		fmt.Println("[neo] investigate --all requires LLM + skill registry — coming soon")
		return
	}

	if *signal != "" {
		fmt.Printf("[neo] investigating signal: %s\n", *signal)
		// TODO: parse JSON signal → run investigator
		fmt.Println("[neo] investigate <signal> requires LLM + skill registry — coming soon")
		return
	}

	fmt.Fprintln(os.Stderr, "usage: neo investigate --all | neo investigate --signal '{...}'")
	os.Exit(1)
}
