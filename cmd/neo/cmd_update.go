package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func cmdUpdate(configPath string) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	source := fs.Bool("source", false, "Update from source (git pull + rebuild)")
	check := fs.Bool("check", false, "Check for updates without installing")
	fs.Parse(os.Args[2:])

	if *check {
		checkForUpdate()
		return
	}

	if *source {
		updateFromSource()
		return
	}

	// Default: try go install first (release binary), fall back to source
	updateFromGoInstall()
}

func checkForUpdate() {
	fmt.Printf("Agent Neo v%s — %s\n\n", version, brand)

	// Check GitHub releases via gh CLI
	out, err := exec.Command("gh", "release", "view", "--repo", "open-auto-intel/agent-neo", "--json", "tagName,publishedAt", "--jq", ".tagName").Output()
	if err != nil {
		// Fall back to git
		fmt.Println("Checking via git...")
		gitCheck()
		return
	}

	latest := strings.TrimSpace(string(out))
	current := "v" + version

	if latest == current {
		fmt.Printf("Up to date: %s\n", current)
	} else {
		fmt.Printf("Current:  %s\n", current)
		fmt.Printf("Latest:   %s\n", latest)
		fmt.Printf("\nRun 'neo update' to install the latest version.\n")
	}
}

func gitCheck() {
	// Find the neo binary's source directory
	neoDir := findNeoSourceDir()
	if neoDir == "" {
		fmt.Println("Cannot determine source directory — use 'neo update --source' from the agent-neo repo")
		return
	}

	cmd := exec.Command("git", "fetch", "--dry-run")
	cmd.Dir = neoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Printf("git fetch failed: %v\n", err)
		return
	}

	if len(strings.TrimSpace(string(out))) == 0 {
		fmt.Println("Up to date (no new commits on remote)")
	} else {
		// Count commits behind
		cmd := exec.Command("git", "rev-list", "--count", "HEAD..origin/main")
		cmd.Dir = neoDir
		countOut, _ := cmd.Output()
		count := strings.TrimSpace(string(countOut))
		fmt.Printf("Behind by %s commit(s). Run 'neo update' to update.\n", count)
	}
}

func updateFromGoInstall() {
	fmt.Printf("[neo] updating via go install...\n")

	cmd := exec.Command("go", "install", "github.com/open-auto-intel/agent-neo/cmd/neo@latest")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Printf("[neo] go install failed: %v\n", err)
		fmt.Println("[neo] trying source update...")
		updateFromSource()
		return
	}

	fmt.Println("[neo] updated successfully via go install")
	printNewVersion()
}

func updateFromSource() {
	neoDir := findNeoSourceDir()
	if neoDir == "" {
		log.Fatal("cannot find agent-neo source directory — clone it first or use go install")
	}

	fmt.Printf("[neo] updating from source in %s\n", neoDir)

	// git pull
	fmt.Println("[neo] git pull...")
	cmd := exec.Command("git", "pull", "--rebase")
	cmd.Dir = neoDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("git pull failed: %v", err)
	}

	// generate skills
	fmt.Println("[neo] generating skills...")
	cmd = exec.Command("make", "generate")
	cmd.Dir = neoDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Run() // non-fatal if make isn't available

	// build
	fmt.Println("[neo] building...")
	binaryName := "neo"
	if runtime.GOOS == "windows" {
		binaryName = "neo.exe"
	}

	cmd = exec.Command("go", "build", "-o", binaryName, "./cmd/neo/")
	cmd.Dir = neoDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("build failed: %v", err)
	}

	// Install to GOPATH/bin
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		home, _ := os.UserHomeDir()
		gopath = filepath.Join(home, "go")
	}
	binDir := filepath.Join(gopath, "bin")
	dest := filepath.Join(binDir, binaryName)
	src := filepath.Join(neoDir, binaryName)

	if err := copyFile(src, dest); err != nil {
		fmt.Printf("[neo] built at %s (could not install to %s: %v)\n", src, dest, err)
	} else {
		fmt.Printf("[neo] installed to %s\n", dest)
	}

	printNewVersion()
}

func findNeoSourceDir() string {
	// Check common locations
	candidates := []string{
		".",                    // current dir
		"../agent-neo",        // sibling
		"~/agent-neo",         // home
	}

	home, _ := os.UserHomeDir()
	for i, c := range candidates {
		candidates[i] = strings.Replace(c, "~", home, 1)
	}

	// Also check GOPATH/src
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		gopath = filepath.Join(home, "go")
	}
	candidates = append(candidates, filepath.Join(gopath, "src/github.com/open-auto-intel/agent-neo"))

	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "cmd", "neo", "main.go")); err == nil {
			abs, _ := filepath.Abs(dir)
			return abs
		}
	}

	return ""
}

func printNewVersion() {
	out, err := exec.Command("neo", "version").Output()
	if err == nil {
		fmt.Printf("[neo] %s", string(out))
	}
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0755)
}
