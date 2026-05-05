package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/skills"
)

func cmdIndex(configPath string) {
	cfg := loadConfig(configPath)

	if cfg.Embeddings.URL == "" || cfg.Qdrant.URL == "" {
		log.Fatal("index requires embeddings.url and qdrant.url in neo.yaml")
	}

	root := ".."
	if len(os.Args) > 2 {
		root = os.Args[2]
	}

	fmt.Printf("[neo] indexing %s into knowledge base...\n", root)

	kb := skills.NewKnowledgeBaseSkill(cfg.Embeddings.URL, cfg.Qdrant.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	result, err := kb.Execute(ctx, map[string]string{"op": "index", "root": root})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Output)
}
