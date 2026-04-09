package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
)

func cmdGenerate() {
	fmt.Println("[neo] generating skills from _templates/skills/*.yaml...")

	cmd := exec.Command("go", "run", "./cmd/neo-generate")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		log.Fatalf("generate failed: %v", err)
	}
}
