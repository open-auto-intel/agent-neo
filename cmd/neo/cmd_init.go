package main

import (
	"flag"
	"log"
	"os"

	"github.com/open-auto-intel/agent-neo/internal/wizard"
)

func cmdInit(configPath string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	output := fs.String("output", "neo.yaml", "Output path for generated config")
	full := fs.Bool("full", false, "Show all configuration sections (including advanced)")
	fs.Parse(os.Args[2:])

	opts := wizard.Options{
		OutputPath: *output,
		Full:       *full,
	}

	if err := wizard.Run(opts); err != nil {
		log.Fatal(err)
	}
}
