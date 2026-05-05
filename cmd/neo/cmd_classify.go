package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/classify"
)

func cmdClassify(configPath string) {
	fs := flag.NewFlagSet("classify", flag.ExitOnError)
	dir := fs.String("dir", ".", "Directory to classify")
	category := fs.String("category", "", "Filter by category (security, reliability, performance, maintainability)")
	format := fs.String("format", "text", "Output format (text, json)")
	fs.Parse(os.Args[2:])

	fmt.Printf("[neo] classifying %s...\n", *dir)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	classifiers := classify.DefaultClassifiers()
	findings := classify.RunAll(ctx, *dir, classifiers)

	if *category != "" {
		findings = classify.FilterByCategory(findings, *category)
	}

	switch *format {
	case "json":
		data, _ := json.MarshalIndent(findings, "", "  ")
		fmt.Println(string(data))
	default:
		fmt.Print(classify.FormatFindings(findings))
	}
}
