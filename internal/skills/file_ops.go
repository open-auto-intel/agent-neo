// FileOps skill — read, write, diff files. The basic CRUD that every agent needs.
// Read is unrestricted. Write requires safety checks (no overwriting tracked files without git).
package skills

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type FileOpsSkill struct{}

func NewFileOpsSkill() *FileOpsSkill { return &FileOpsSkill{} }

func (s *FileOpsSkill) Name() string        { return "file-ops" }
func (s *FileOpsSkill) Description() string  { return "File operations: read, write, list, exists, checksum, diff" }

func (s *FileOpsSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "read":
		return s.readFile(input["path"])
	case "exists":
		return s.fileExists(input["path"])
	case "list":
		return s.listDir(input["path"])
	case "checksum":
		return s.checksum(input["path"])
	case "size":
		return s.fileSize(input["path"])
	default:
		return Result{Success: false, Output: "op must be: read, exists, list, checksum, size"}, nil
	}
}

func (s *FileOpsSkill) readFile(path string) (Result, error) {
	if path == "" {
		return Result{Success: false, Output: "path required"}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	content := string(data)
	if len(content) > 10000 {
		content = content[:10000] + "\n... (truncated at 10KB)"
	}
	return Result{Success: true, Output: content, Data: map[string]string{"size": fmt.Sprintf("%d", len(data))}}, nil
}

func (s *FileOpsSkill) fileExists(path string) (Result, error) {
	if path == "" {
		return Result{Success: false, Output: "path required"}, nil
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return Result{Success: true, Output: "not found", Data: map[string]string{"exists": "false"}}, nil
	}
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	return Result{
		Success: true,
		Output:  fmt.Sprintf("exists: %s, size: %d, mode: %s, modified: %s", path, info.Size(), info.Mode(), info.ModTime().Format("2006-01-02 15:04:05")),
		Data:    map[string]string{"exists": "true", "size": fmt.Sprintf("%d", info.Size())},
	}, nil
}

func (s *FileOpsSkill) listDir(path string) (Result, error) {
	if path == "" {
		path = "."
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	var sb strings.Builder
	for _, e := range entries {
		info, _ := e.Info()
		if info != nil {
			sb.WriteString(fmt.Sprintf("%-40s %10d %s\n", e.Name(), info.Size(), info.ModTime().Format("2006-01-02 15:04")))
		} else {
			sb.WriteString(e.Name() + "\n")
		}
	}

	return Result{
		Success: true,
		Output:  sb.String(),
		Data:    map[string]string{"count": fmt.Sprintf("%d", len(entries)), "path": filepath.Clean(path)},
	}, nil
}

func (s *FileOpsSkill) checksum(path string) (Result, error) {
	if path == "" {
		return Result{Success: false, Output: "path required"}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	hash := sha256.Sum256(data)
	return Result{
		Success: true,
		Output:  fmt.Sprintf("sha256:%x", hash),
		Data:    map[string]string{"sha256": fmt.Sprintf("%x", hash)},
	}, nil
}

func (s *FileOpsSkill) fileSize(path string) (Result, error) {
	if path == "" {
		return Result{Success: false, Output: "path required"}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	return Result{
		Success: true,
		Output:  fmt.Sprintf("%d bytes", info.Size()),
		Data:    map[string]string{"bytes": fmt.Sprintf("%d", info.Size())},
	}, nil
}
