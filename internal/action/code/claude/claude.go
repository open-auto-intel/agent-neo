// Package claude implements the CodeAgent using Claude Code CLI.
// Supports atomic fixes, read-only investigation, worktree-isolated agentic fixes,
// and contextual code review. Each invocation is serialized via the coordinator's tier lock.
//
// Investigate() and FixInWorktree() use --output-format stream-json to capture
// Claude's tool call traces for training data collection.
package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/action"
)

// CodeAgent writes code fixes and performs investigations via Claude Code CLI.
type CodeAgent struct {
	claudePath    string
	model         string
	gitSSHCommand string
	gitConfigFile string
}

// New creates a Claude Code agent.
func New(claudePath, model, gitSSHCommand, gitConfigFile string) *CodeAgent {
	if claudePath == "" {
		claudePath = "claude"
	}
	if model == "" {
		model = "sonnet"
	}
	return &CodeAgent{
		claudePath:    claudePath,
		model:         model,
		gitSSHCommand: gitSSHCommand,
		gitConfigFile: gitConfigFile,
	}
}

// Fix invokes Claude Code CLI to apply a code fix in the given service directory.
// Legacy atomic mode — single prompt, no iteration, no trace capture.
func (a *CodeAgent) Fix(ctx context.Context, serviceDir string, prompt string) (action.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, a.claudePath,
		"--print",
		"--output-format", "json",
		"--model", a.model,
		"-p", prompt,
	)
	cmd.Dir = serviceDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		return action.Result{
			Success: false,
			Message: fmt.Sprintf("claude exit error: %v", err),
			Details: map[string]string{"output": truncate(string(output), 2000)},
		}, err
	}

	return a.parseJSONResult(output, "fix applied")
}

// Investigate runs Claude Code in read-only mode (--permission-mode plan).
// Uses stream-json to capture tool call traces for training data.
func (a *CodeAgent) Investigate(ctx context.Context, serviceDir, prompt string) (action.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, a.claudePath,
		"--print",
		"--verbose",
		"--model", a.model,
		"--permission-mode", "plan",
		"--output-format", "stream-json",
		"-p", prompt,
	)
	cmd.Dir = serviceDir

	log.Printf("[neo] t3: investigate starting in %s (model=%s, stream-json)", serviceDir, a.model)

	return a.runWithStreamCapture(cmd)
}

// FixInWorktree runs Claude Code with full tool access in an isolated git worktree.
// Uses stream-json to capture tool call traces for training data.
func (a *CodeAgent) FixInWorktree(ctx context.Context, worktreeServiceDir, prompt string) (action.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, a.claudePath,
		"--print",
		"--verbose",
		"--model", a.model,
		"--allow-dangerously-skip-permissions",
		"--dangerously-skip-permissions",
		"--output-format", "stream-json",
		"-p", prompt,
	)
	cmd.Dir = worktreeServiceDir

	log.Printf("[neo] t3: fix-in-worktree starting in %s (stream-json)", worktreeServiceDir)

	return a.runWithStreamCapture(cmd)
}

// runWithStreamCapture executes a Claude CLI command and parses stream-json output
// to capture tool call traces alongside the final result.
//
// Stream-json format (newline-delimited JSON):
//   {"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","id":"toolu_...","input":{...}}]}}
//   {"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_..."}]},"tool_use_result":"..."}
//   {"type":"result","result":"final text","total_cost_usd":0.05}
func (a *CodeAgent) runWithStreamCapture(cmd *exec.Cmd) (action.Result, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return action.Result{Success: false, Message: "stdout pipe: " + err.Error()}, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return action.Result{Success: false, Message: "start: " + err.Error()}, err
	}

	var transcript []action.ToolCallRecord
	var finalResult string
	var totalCost float64
	var inputTokens, outputTokens, cacheCreateTokens, cacheReadTokens int
	var durationMS float64

	// Track pending tool calls by ID for matching results
	pendingCalls := make(map[string]int) // tool_use_id → index in transcript

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<20) // 1MB line buffer

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var event streamEvent
		if err := json.Unmarshal(line, &event); err != nil {
			continue // skip non-JSON lines
		}

		switch event.Type {
		case "assistant":
			for _, part := range event.Message.Content {
				if part.Type == "tool_use" && part.Name != "" {
					argsJSON, _ := json.Marshal(part.Input)
					rec := action.ToolCallRecord{
						Tool: part.Name,
						Args: string(argsJSON),
					}
					pendingCalls[part.ID] = len(transcript)
					transcript = append(transcript, rec)
					log.Printf("[neo] t3:   tool call: %s(%s)", part.Name, truncate(string(argsJSON), 100))
				}
			}

		case "user":
			// Match tool results to their calls
			if event.ToolUseResult != "" {
				for _, part := range event.Message.Content {
					if part.Type == "tool_result" && part.ToolUseID != "" {
						if idx, ok := pendingCalls[part.ToolUseID]; ok && idx < len(transcript) {
							transcript[idx].Result = truncate(event.ToolUseResult, 2000)
							delete(pendingCalls, part.ToolUseID)
						}
					}
				}
				// Fallback: if no tool_use_id match, attach to last pending
				if len(pendingCalls) > 0 && len(transcript) > 0 {
					last := len(transcript) - 1
					if transcript[last].Result == "" {
						transcript[last].Result = truncate(event.ToolUseResult, 2000)
					}
				}
			}

		case "result":
			finalResult = event.Result
			totalCost = event.TotalCostUSD
			durationMS = event.DurationMS
			inputTokens = event.Usage.InputTokens
			outputTokens = event.Usage.OutputTokens
			cacheCreateTokens = event.Usage.CacheCreationInputTokens
			cacheReadTokens = event.Usage.CacheReadInputTokens
		}
	}

	if err := cmd.Wait(); err != nil {
		// Still return what we captured — partial results are useful
		return action.Result{
			Success:        false,
			Message:        fmt.Sprintf("claude exit error: %v", err),
			Details:        map[string]string{"output": truncate(finalResult, 4000)},
			ToolTranscript: transcript,
		}, err
	}

	log.Printf("[neo] t3: stream complete — %d tool calls, cost=$%.4f, tokens=%d/%d (in/out), duration=%.0fms",
		len(transcript), totalCost, inputTokens, outputTokens, durationMS)

	return action.Result{
		Success:        true,
		Message:        "complete",
		Details: map[string]string{
			"output":               truncate(finalResult, 4000),
			"cost_usd":             fmt.Sprintf("%.4f", totalCost),
			"tool_calls":           fmt.Sprintf("%d", len(transcript)),
			"input_tokens":         fmt.Sprintf("%d", inputTokens),
			"output_tokens":        fmt.Sprintf("%d", outputTokens),
			"cache_creation_tokens": fmt.Sprintf("%d", cacheCreateTokens),
			"cache_read_tokens":    fmt.Sprintf("%d", cacheReadTokens),
			"duration_ms":          fmt.Sprintf("%.0f", durationMS),
		},
		ToolTranscript: transcript,
	}, nil
}

// streamEvent represents a single line from Claude Code's stream-json output.
type streamEvent struct {
	Type    string `json:"type"` // "system", "assistant", "user", "result"
	Message struct {
		Content []streamContentPart `json:"content"`
	} `json:"message"`
	ToolUseResult string  `json:"tool_use_result"`
	Result        string  `json:"result"`
	TotalCostUSD  float64 `json:"total_cost_usd"`
	DurationMS    float64 `json:"duration_ms"`
	NumTurns      int     `json:"num_turns"`
	Usage         struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// streamContentPart is a single content item in a stream-json message.
type streamContentPart struct {
	Type       string          `json:"type"` // "text", "tool_use", "tool_result"
	Name       string          `json:"name"` // tool name (for tool_use)
	ID         string          `json:"id"`   // tool call ID (for tool_use)
	Input      json.RawMessage `json:"input"`
	Text       string          `json:"text"`
	ToolUseID  string          `json:"tool_use_id"` // for tool_result
}

// Review invokes Claude Code opus to review a diff (atomic, no tool access).
func (a *CodeAgent) Review(ctx context.Context, diff string, reviewContext string) (approved bool, feedback string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	prompt := fmt.Sprintf(`Review this code change. Context: %s

Diff:
%s

Respond with JSON: {"approved": true/false, "feedback": "explanation"}
If the change is correct, safe, and follows Go conventions, approve it.
If there are issues, reject with specific feedback.`, reviewContext, diff)

	cmd := exec.CommandContext(ctx, a.claudePath,
		"--print",
		"--output-format", "json",
		"--model", "opus",
		"-p", prompt,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("review failed: %v", err), err
	}

	var resp struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(output, &resp); err == nil {
		var review struct {
			Approved bool   `json:"approved"`
			Feedback string `json:"feedback"`
		}
		inner := strings.TrimSpace(resp.Result)
		if strings.HasPrefix(inner, "```") {
			lines := strings.Split(inner, "\n")
			if len(lines) > 2 {
				inner = strings.Join(lines[1:len(lines)-1], "\n")
			}
		}
		if err := json.Unmarshal([]byte(inner), &review); err == nil {
			return review.Approved, review.Feedback, nil
		}
	}

	return false, "could not parse review response: " + truncate(string(output), 500), nil
}

// CreateWorktree creates an isolated git worktree for a branch.
func (a *CodeAgent) CreateWorktree(repoRoot, branch string) (string, error) {
	worktreePath := filepath.Join(os.TempDir(), "neo-worktree-"+branch)

	if _, err := os.Stat(worktreePath); err == nil {
		a.RemoveWorktree(repoRoot, worktreePath)
	}

	// Delete existing branch if leftover from a previous failed run
	delBranch := exec.Command("git", "branch", "-D", branch)
	delBranch.Dir = repoRoot
	delBranch.Run() // ignore error — branch may not exist

	cmd := exec.Command("git", "worktree", "add", worktreePath, "-b", branch, "master")
	cmd.Dir = repoRoot
	cmd.Env = a.gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git worktree add: %v\n%s", err, out)
	}

	// Initialize submodules in the worktree so vendor dirs and service code are available
	subCmd := exec.Command("git", "submodule", "update", "--init")
	subCmd.Dir = worktreePath
	subCmd.Env = a.gitEnv()
	if subOut, subErr := subCmd.CombinedOutput(); subErr != nil {
		log.Printf("WARN t3 => git submodule init in worktree: %v (%s)", subErr, strings.TrimSpace(string(subOut)))
	}

	log.Printf("[neo] t3: created worktree at %s (branch: %s, submodules initialized)", worktreePath, branch)
	return worktreePath, nil
}

// RemoveWorktree removes a git worktree and cleans up.
func (a *CodeAgent) RemoveWorktree(repoRoot, worktreePath string) error {
	cmd := exec.Command("git", "worktree", "remove", "--force", worktreePath)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("WARN t3 => git worktree remove: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	if _, err := os.Stat(worktreePath); err == nil {
		os.RemoveAll(worktreePath)
	}

	prune := exec.Command("git", "worktree", "prune")
	prune.Dir = repoRoot
	prune.Run()

	log.Printf("[neo] t3: removed worktree %s", worktreePath)
	return nil
}

// GitCmd runs a git command with the agent's identity.
func (a *CodeAgent) GitCmd(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = a.gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

func (a *CodeAgent) gitEnv() []string {
	env := os.Environ()
	if a.gitSSHCommand != "" {
		env = append(env, "GIT_SSH_COMMAND="+a.gitSSHCommand)
	}
	if a.gitConfigFile != "" {
		env = append(env, "GIT_CONFIG_GLOBAL="+a.gitConfigFile)
	}
	return env
}

func (a *CodeAgent) parseJSONResult(output []byte, successMsg string) (action.Result, error) {
	var resp struct {
		Result string `json:"result"`
		Model  string `json:"model"`
	}
	if jsonErr := json.Unmarshal(output, &resp); jsonErr != nil {
		return action.Result{
			Success: true,
			Message: successMsg + " (raw output)",
			Details: map[string]string{"output": truncate(string(output), 4000)},
		}, nil
	}

	return action.Result{
		Success: true,
		Message: successMsg,
		Details: map[string]string{
			"output": truncate(resp.Result, 4000),
			"model":  resp.Model,
		},
	}, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
