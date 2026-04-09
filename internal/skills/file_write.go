// FileWrite skill — write file contents with safety constraints.
// Restricted to configured service directories only. Blocks writes to .git/, vendor/, go.mod, go.sum.
package skills

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileWriteSkill writes files within allowed service directories.
type FileWriteSkill struct {
	allowedRoots []string
}

// NewFileWriteSkill creates a file-write skill restricted to the given directories.
func NewFileWriteSkill(allowedRoots []string) *FileWriteSkill {
	resolved := make([]string, 0, len(allowedRoots))
	for _, r := range allowedRoots {
		abs, err := filepath.Abs(r)
		if err == nil {
			resolved = append(resolved, abs)
		}
	}
	return &FileWriteSkill{allowedRoots: resolved}
}

func (s *FileWriteSkill) Name() string        { return "file-write" }
func (s *FileWriteSkill) Description() string  { return "Write file contents (restricted to service directories, no .git/vendor/go.mod)" }

func (s *FileWriteSkill) Execute(_ context.Context, input map[string]string) (Result, error) {
	path := input["path"]
	content := input["content"]

	if path == "" {
		return Result{Success: false, Output: "path required"}, nil
	}
	if content == "" {
		return Result{Success: false, Output: "content required"}, nil
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("invalid path: %v", err)}, nil
	}

	allowed := false
	for _, root := range s.allowedRoots {
		if strings.HasPrefix(absPath, root+"/") || absPath == root {
			allowed = true
			break
		}
	}
	if !allowed {
		return Result{Success: false, Output: fmt.Sprintf("path %s not under any allowed service directory", absPath)}, nil
	}

	lower := strings.ToLower(absPath)
	blockedSegments := []string{"/.git/", "/vendor/", "/.git"}
	for _, seg := range blockedSegments {
		if strings.Contains(lower, seg) {
			return Result{Success: false, Output: fmt.Sprintf("writes to %s are blocked", seg)}, nil
		}
	}
	base := filepath.Base(absPath)
	blockedFiles := []string{"go.mod", "go.sum", ".gitignore", ".gitmodules"}
	for _, bf := range blockedFiles {
		if base == bf {
			return Result{Success: false, Output: fmt.Sprintf("writes to %s are blocked — use go-tools for module management", bf)}, nil
		}
	}

	if len(content) > 100*1024 {
		return Result{Success: false, Output: fmt.Sprintf("content too large: %d bytes (max 100KB)", len(content))}, nil
	}

	for _, b := range []byte(content) {
		if b == 0 {
			return Result{Success: false, Output: "content appears to be binary (contains null bytes)"}, nil
		}
	}

	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("mkdir failed: %v", err)}, nil
	}

	if err := os.WriteFile(absPath, []byte(content), 0644); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("write failed: %v", err)}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("wrote %d bytes to %s", len(content), absPath),
		Data:    map[string]string{"path": absPath, "bytes": fmt.Sprintf("%d", len(content))},
	}, nil
}
