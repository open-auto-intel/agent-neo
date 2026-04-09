package main

import (
	"flag"
	"fmt"
	"os"
)

func cmdDatabridge(configPath string) {
	fs := flag.NewFlagSet("databridge", flag.ExitOnError)
	sourceEnv := fs.String("source", "production", "Source environment name")
	targetEnv := fs.String("target", "staging", "Target environment name")
	table := fs.String("table", "", "Specific table to compare (empty = all)")
	output := fs.String("output", "", "Write sync scripts to this directory")
	fs.Parse(os.Args[2:])

	_ = configPath

	fmt.Printf("[neo] data bridge: comparing %s → %s\n", *sourceEnv, *targetEnv)

	if *table != "" {
		fmt.Printf("[neo] table: %s\n", *table)
	} else {
		fmt.Println("[neo] comparing all shared tables")
	}

	// TODO: connect to source + target databases from config
	// environments configured in neo.yaml:
	//   environments:
	//     - name: production
	//       database: {host: ..., name: ...}
	//     - name: staging
	//       database: {host: ..., name: ...}

	fmt.Println("[neo] databridge requires database connections for both environments")
	fmt.Println("      configure environments in neo.yaml")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  neo databridge --source production --target staging")
	fmt.Println("  neo databridge --source production --target staging --table users")
	fmt.Println("  neo databridge --source production --target staging --output ./sync-scripts/")

	_ = output
}
