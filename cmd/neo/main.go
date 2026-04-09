// Agent Neo — A.I. Recon (Automated Intelligent Reconnaissance)
//
// You don't need to think about air, it's just there, keeping everything alive...
// just like Neo.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	version = "0.1.0"
	brand   = "A.I. Recon"
	full    = "Automated Intelligent Reconnaissance"
)

func main() {
	if len(os.Args) < 2 {
		printHelp()
		os.Exit(0)
	}

	cmd := os.Args[1]

	// Global flags that can appear before the subcommand
	configPath := ""
	for i, arg := range os.Args[1:] {
		if arg == "-config" || arg == "--config" {
			if i+2 < len(os.Args) {
				configPath = os.Args[i+2]
				// Remove -config and its value from args
				os.Args = append(os.Args[:i+1], os.Args[i+3:]...)
			}
			break
		}
		if strings.HasPrefix(arg, "-config=") || strings.HasPrefix(arg, "--config=") {
			configPath = strings.SplitN(arg, "=", 2)[1]
			os.Args = append(os.Args[:i+1], os.Args[i+2:]...)
			break
		}
	}

	if len(os.Args) < 2 {
		printHelp()
		os.Exit(0)
	}

	cmd = os.Args[1]

	switch cmd {
	case "version", "-v", "--version":
		fmt.Printf("Agent Neo v%s — %s (%s)\n", version, brand, full)

	case "help", "-h", "--help":
		printHelp()

	case "recon":
		cmdRecon(configPath)

	case "investigate":
		cmdInvestigate(configPath)

	case "sweep":
		cmdSweep(configPath)

	case "review":
		cmdReview(configPath)

	case "teach":
		cmdTeach(configPath)

	case "hunt":
		cmdHunt(configPath)

	case "classify":
		cmdClassify(configPath)

	case "admin":
		cmdAdmin(configPath)

	case "login":
		cmdLogin(configPath)

	case "logout":
		cmdLogout(configPath)

	case "update":
		cmdUpdate(configPath)

	case "graph":
		cmdGraph(configPath)

	case "gaps":
		cmdGaps(configPath)

	case "databridge":
		cmdDatabridge(configPath)

	case "status":
		cmdStatus(configPath)

	case "serve":
		cmdServe(configPath)

	case "test":
		cmdTest(configPath)

	case "index":
		cmdIndex(configPath)

	case "generate":
		cmdGenerate()

	case "init":
		cmdInit(configPath)

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printHelp()
		os.Exit(1)
	}
}

func printHelp() {
	env := detectEnvironment()

	fmt.Printf(`Agent Neo v%s — %s
%s

You don't need to think about air, it's just there,
keeping everything alive... just like Neo.

Usage: neo <command> [flags]

Recon & Investigation:
  recon          Observe all sources, report signals to stdout
  investigate    Investigate a signal interactively
  sweep          Run a single T1/T2/T3 cycle
  review         Review open PRs/MRs (Opus)
  status         Show open incidents, observer health, last sweep

Bug Hunting:
  hunt           Proactively hunt for bugs in local repos
  classify       Run static analysis classifiers (no LLM)

Operations:
  serve          Run in continuous service mode (event loop + API)
  teach          Teach Neo a pattern from the CLI
  init           Discover environment, generate neo.yaml

Testing & Tooling:
  test           Evaluate LLM reasoning and tool-use
  index          Index codebase into knowledge base (Qdrant)
  generate       Generate skills from _templates/*.yaml

Knowledge:
  graph          Traverse the knowledge graph (micro to macro)
  gaps           Detect and fill observability gaps (missing alerts, metrics, runbooks)
  databridge     Compare environments + generate sync scripts (human-in-the-loop)

Enterprise:
  admin          Platform team controls (queue, workers, costs, throttle)

Auth:
  login          Authenticate via SSO (opens browser)
  logout         Clear local auth token

Maintenance:
  update         Self-update (go install or git pull + rebuild)
  update --check Check for updates without installing
  update --source Update from source (git pull + make build)

Info:
  version        Print version
  help           Show this help

Global flags:
  -config PATH   Path to neo.yaml (default: ./neo.yaml or ~/.config/neo/neo.yaml)

%s`, version, brand, full, env)
}

func detectEnvironment() string {
	var found []string

	checks := []struct {
		name string
		cmd  string
		args []string
	}{
		{"gh", "gh", []string{"auth", "status"}},
		{"kubectl", "kubectl", []string{"version", "--client", "--short"}},
		{"aws", "aws", []string{"--version"}},
		{"gcloud", "gcloud", []string{"--version"}},
		{"az", "az", []string{"version"}},
		{"docker", "docker", []string{"--version"}},
		{"terraform", "terraform", []string{"version"}},
		{"ollama", "ollama", []string{"--version"}},
	}

	for _, c := range checks {
		if _, err := exec.LookPath(c.cmd); err == nil {
			found = append(found, c.name)
		}
	}

	if len(found) == 0 {
		return ""
	}

	return fmt.Sprintf("Detected tools: %s\n", strings.Join(found, ", "))
}
