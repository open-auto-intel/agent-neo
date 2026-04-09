// GitOps skill — git operations for inspection and branch management.
// All commands are atomic (no pipes, no compound). Uses configured SSH key.
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

type GitOpsSkill struct {
	sshCommand   string
	writeEnabled bool
	authorName   string
	authorEmail  string
}

func NewGitOpsSkill(sshCommand string) *GitOpsSkill {
	return &GitOpsSkill{
		sshCommand:  sshCommand,
		authorName:  "Neo",
		authorEmail: "agent-neo@localhost",
	}
}

// NewGitOpsSkillWithWrite creates a git-ops skill with write operations enabled.
func NewGitOpsSkillWithWrite(sshCommand, authorName, authorEmail string) *GitOpsSkill {
	if authorName == "" {
		authorName = "Neo"
	}
	if authorEmail == "" {
		authorEmail = "agent-neo@localhost"
	}
	return &GitOpsSkill{
		sshCommand:   sshCommand,
		writeEnabled: true,
		authorName:   authorName,
		authorEmail:  authorEmail,
	}
}

func (s *GitOpsSkill) Name() string { return "git-ops" }
func (s *GitOpsSkill) Description() string {
	if s.writeEnabled {
		return "Git operations: log, diff, blame, branches, tags, show, status, checkout-branch, add, commit, push, diff-staged"
	}
	return "Git operations: log, diff, blame, branch list, tag list, show commit"
}

func (s *GitOpsSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	dir := input["dir"]
	if dir == "" {
		return Result{Success: false, Output: "no dir specified"}, nil
	}
	op := input["op"]

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch op {
	case "log":
		n := input["n"]
		if n == "" {
			n = "10"
		}
		cmd = exec.CommandContext(ctx, "git", "log", "--oneline", "-"+n)
	case "diff":
		ref := input["ref"]
		if ref == "" {
			ref = "HEAD~1"
		}
		cmd = exec.CommandContext(ctx, "git", "diff", ref, "--stat")
	case "blame":
		file := input["file"]
		if file == "" {
			return Result{Success: false, Output: "blame requires file"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "blame", "--line-porcelain", "-L", "1,20", file)
	case "branches":
		cmd = exec.CommandContext(ctx, "git", "branch", "-a")
	case "tags":
		cmd = exec.CommandContext(ctx, "git", "tag", "--sort=-version:refname", "-l")
	case "show":
		ref := input["ref"]
		if ref == "" {
			ref = "HEAD"
		}
		cmd = exec.CommandContext(ctx, "git", "show", "--stat", ref)
	case "status":
		cmd = exec.CommandContext(ctx, "git", "status", "--porcelain")
	case "diff-staged":
		cmd = exec.CommandContext(ctx, "git", "diff", "--cached")

	// Write operations — gated by writeEnabled
	case "checkout-branch":
		if !s.writeEnabled {
			return Result{Success: false, Output: "write operations not enabled"}, nil
		}
		branch := input["branch"]
		if branch == "" {
			return Result{Success: false, Output: "branch name required"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "checkout", "-b", branch)
	case "add":
		if !s.writeEnabled {
			return Result{Success: false, Output: "write operations not enabled"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "add", "-A")
	case "commit":
		if !s.writeEnabled {
			return Result{Success: false, Output: "write operations not enabled"}, nil
		}
		msg := input["message"]
		if msg == "" {
			return Result{Success: false, Output: "commit message required"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "commit", "-m", msg)
		cmd.Env = append(cmd.Environ(),
			"GIT_AUTHOR_NAME="+s.authorName,
			"GIT_AUTHOR_EMAIL="+s.authorEmail,
			"GIT_COMMITTER_NAME="+s.authorName,
			"GIT_COMMITTER_EMAIL="+s.authorEmail,
		)
	case "push":
		if !s.writeEnabled {
			return Result{Success: false, Output: "write operations not enabled"}, nil
		}
		branch := input["branch"]
		if branch == "" {
			return Result{Success: false, Output: "branch name required"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "push", "origin", branch)
	case "checkout-master":
		if !s.writeEnabled {
			return Result{Success: false, Output: "write operations not enabled"}, nil
		}
		cmd = exec.CommandContext(ctx, "git", "checkout", "master")
	default:
		valid := "log, diff, blame, branches, tags, show, status"
		if s.writeEnabled {
			valid += ", diff-staged, checkout-branch, add, commit, push, checkout-master"
		}
		return Result{Success: false, Output: "unknown op: " + op + " (valid: " + valid + ")"}, nil
	}

	cmd.Dir = dir
	if s.sshCommand != "" {
		cmd.Env = append(cmd.Environ(), "GIT_SSH_COMMAND="+s.sshCommand)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s: %v", op, err)}, nil
	}

	return Result{Success: true, Output: string(out)}, nil
}
