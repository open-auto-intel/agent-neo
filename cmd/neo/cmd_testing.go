package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/skills"
)

func cmdTest(configPath string) {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, `usage: neo test <subcommand>

Subcommands:
  llm                  Evaluate LLM reasoning + code generation
  llm --tool-use       Evaluate LLM tool-use (skill invocation)
  llm --all            Full evaluation suite
  investigate          Test investigation pipeline
  investigate --preset <name>  Test a specific preset
  investigate --all    Test all presets
  investigate --list   List available presets`)
		os.Exit(1)
	}

	sub := os.Args[2]
	switch sub {
	case "llm":
		cmdTestLLM(configPath)
	case "investigate":
		cmdTestInvestigate(configPath)
	default:
		fmt.Fprintf(os.Stderr, "unknown test subcommand: %s\n", sub)
		os.Exit(1)
	}
}

func cmdTestLLM(configPath string) {
	cfg := loadConfig(configPath)

	fs := flag.NewFlagSet("test llm", flag.ExitOnError)
	url := fs.String("url", cfg.LLM.Ollama.URL, "Ollama server URL")
	model := fs.String("model", cfg.LLM.Ollama.Model, "Model name to test")
	toolUse := fs.Bool("tool-use", false, "Run tool-use evaluation")
	all := fs.Bool("all", false, "Run full suite (reasoning + code + tool-use)")
	fs.Parse(os.Args[3:])

	if *url == "" {
		log.Fatal("test llm requires ollama URL (via config or -url flag)")
	}

	fmt.Printf("[neo] testing %s @ %s\n", *model, *url)

	evalSkill := skills.NewLLMEvalSkill()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	op := "eval"
	if *toolUse {
		op = "tool-use"
	}
	if *all {
		op = "all"
	}

	result, err := evalSkill.Execute(ctx, map[string]string{
		"op":    op,
		"url":   *url,
		"model": *model,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Output)
}

func cmdTestInvestigate(configPath string) {
	fmt.Println("[neo] test investigate — coming soon")
	// TODO: wire test-investigate pipeline
}
