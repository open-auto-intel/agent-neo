// WikiSync skill — sync documentation from source files to wiki platforms.
// Supports GitLab wiki (git-based), GitHub wiki (git-based), and Confluence (REST API).
//
// Source files are read locally. Wiki content is pushed via git clone+commit+push
// (GitLab/GitHub) or REST API (Confluence).
//
// Register: skillReg.Register(skills.NewWikiSyncSkill(wikiType, wikiURL, token, repoRoot))
package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// WikiSyncSkill syncs documentation to wiki platforms.
type WikiSyncSkill struct {
	wikiType string // "gitlab", "github", "confluence"
	wikiURL  string // GitLab/GitHub wiki git URL, or Confluence base URL
	token    string // API token (Confluence only — git wikis use SSH)
	repoRoot string // local monorepo root to read source files from
	client   *http.Client
}

// NewWikiSyncSkill creates a wiki sync skill.
// wikiType: "gitlab", "github", or "confluence"
// wikiURL: for git wikis, the clone URL; for Confluence, the base API URL
func NewWikiSyncSkill(wikiType, wikiURL, token, repoRoot string) *WikiSyncSkill {
	return &WikiSyncSkill{
		wikiType: wikiType,
		wikiURL:  wikiURL,
		token:    token,
		repoRoot: repoRoot,
		client:   &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *WikiSyncSkill) Name() string        { return "wiki-sync" }
func (s *WikiSyncSkill) Description() string {
	return "Sync documentation from source files to wiki (GitLab wiki, GitHub wiki, or Confluence)"
}

func (s *WikiSyncSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "push":
		return s.pushPage(ctx, input["source"], input["page"])
	case "pull":
		return s.pullPage(ctx, input["page"])
	case "list":
		return s.listPages(ctx)
	case "diff":
		return s.diffPage(ctx, input["source"], input["page"])
	case "sync-all":
		return s.syncAll(ctx, input["mapping"])
	default:
		return Result{Success: false, Output: "op must be: push, pull, list, diff, sync-all"}, nil
	}
}

// pushPage reads a local file and pushes it to the wiki.
func (s *WikiSyncSkill) pushPage(ctx context.Context, source, page string) (Result, error) {
	if source == "" || page == "" {
		return Result{Success: false, Output: "source (local file path) and page (wiki page name) required"}, nil
	}

	content, err := os.ReadFile(filepath.Join(s.repoRoot, source))
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("read %s: %v", source, err)}, nil
	}

	switch s.wikiType {
	case "gitlab", "github":
		return s.pushPageGit(ctx, page, string(content))
	case "confluence":
		return s.pushPageConfluence(ctx, page, string(content))
	default:
		return Result{Success: false, Output: "unknown wiki type: " + s.wikiType}, nil
	}
}

// pushPageGit clones the wiki repo, writes the page, commits, and pushes.
func (s *WikiSyncSkill) pushPageGit(ctx context.Context, page, content string) (Result, error) {
	// Clone wiki to temp dir
	tmpDir, err := os.MkdirTemp("", "neo-wiki-*")
	if err != nil {
		return Result{Success: false, Output: "create temp dir: " + err.Error()}, nil
	}
	defer os.RemoveAll(tmpDir)

	// Clone
	cloneCmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", s.wikiURL, tmpDir)
	if out, err := cloneCmd.CombinedOutput(); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("git clone wiki: %v\n%s", err, string(out))}, nil
	}

	// Write page
	pagePath := filepath.Join(tmpDir, page+".md")
	if err := os.MkdirAll(filepath.Dir(pagePath), 0755); err != nil {
		return Result{Success: false, Output: "mkdir: " + err.Error()}, nil
	}
	if err := os.WriteFile(pagePath, []byte(content), 0644); err != nil {
		return Result{Success: false, Output: "write page: " + err.Error()}, nil
	}

	// Commit + push
	for _, args := range [][]string{
		{"add", "-A"},
		{"commit", "-m", fmt.Sprintf("sync: %s (neo wiki-sync)", page)},
		{"push"},
	} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = tmpDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Neo",
			"GIT_AUTHOR_EMAIL=agent-neo@localhost",
			"GIT_COMMITTER_NAME=Neo",
			"GIT_COMMITTER_EMAIL=agent-neo@localhost",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			// "nothing to commit" is not an error
			if strings.Contains(string(out), "nothing to commit") {
				return Result{Success: true, Output: fmt.Sprintf("%s is already up to date", page)}, nil
			}
			return Result{Success: false, Output: fmt.Sprintf("git %s: %v\n%s", args[0], err, string(out))}, nil
		}
	}

	return Result{Success: true, Output: fmt.Sprintf("pushed %s to wiki", page)}, nil
}

// pushPageConfluence creates or updates a Confluence page via REST API.
func (s *WikiSyncSkill) pushPageConfluence(ctx context.Context, page, content string) (Result, error) {
	// Search for existing page
	searchURL := fmt.Sprintf("%s/rest/api/content?title=%s&expand=version", s.wikiURL, page)
	req, _ := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
	s.setConfluenceAuth(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: "confluence search: " + err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var searchResult struct {
		Results []struct {
			ID      string `json:"id"`
			Version struct {
				Number int `json:"number"`
			} `json:"version"`
		} `json:"results"`
	}
	json.Unmarshal(body, &searchResult)

	// Convert markdown to Confluence storage format (basic — wraps in code block for now)
	storageContent := fmt.Sprintf(`<ac:structured-macro ac:name="markdown"><ac:plain-text-body><![CDATA[%s]]></ac:plain-text-body></ac:structured-macro>`, content)

	if len(searchResult.Results) > 0 {
		// Update existing page
		existing := searchResult.Results[0]
		payload := map[string]interface{}{
			"version": map[string]int{"number": existing.Version.Number + 1},
			"title":   page,
			"type":    "page",
			"body": map[string]interface{}{
				"storage": map[string]string{
					"value":          storageContent,
					"representation": "storage",
				},
			},
		}
		data, _ := json.Marshal(payload)
		putURL := fmt.Sprintf("%s/rest/api/content/%s", s.wikiURL, existing.ID)
		req, _ := http.NewRequestWithContext(ctx, "PUT", putURL, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		s.setConfluenceAuth(req)

		resp, err := s.client.Do(req)
		if err != nil {
			return Result{Success: false, Output: "confluence update: " + err.Error()}, nil
		}
		defer resp.Body.Close()

		if resp.StatusCode != 200 {
			respBody, _ := io.ReadAll(resp.Body)
			return Result{Success: false, Output: fmt.Sprintf("confluence HTTP %d: %s", resp.StatusCode, string(respBody))}, nil
		}
		return Result{Success: true, Output: fmt.Sprintf("updated confluence page: %s (v%d)", page, existing.Version.Number+1)}, nil
	}

	// Create new page (need space key)
	return Result{Success: false, Output: "page not found — create via Confluence UI first, then sync updates"}, nil
}

// pullPage reads a page from the wiki.
func (s *WikiSyncSkill) pullPage(ctx context.Context, page string) (Result, error) {
	if page == "" {
		return Result{Success: false, Output: "page name required"}, nil
	}

	switch s.wikiType {
	case "confluence":
		searchURL := fmt.Sprintf("%s/rest/api/content?title=%s&expand=body.storage", s.wikiURL, page)
		req, _ := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
		s.setConfluenceAuth(req)
		resp, err := s.client.Do(req)
		if err != nil {
			return Result{Success: false, Output: err.Error()}, nil
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return Result{Success: true, Output: string(body)}, nil
	default:
		return Result{Success: false, Output: "pull only supported for Confluence — git wikis use 'git pull'"}, nil
	}
}

// listPages lists wiki pages.
func (s *WikiSyncSkill) listPages(ctx context.Context) (Result, error) {
	switch s.wikiType {
	case "confluence":
		req, _ := http.NewRequestWithContext(ctx, "GET", s.wikiURL+"/rest/api/content?limit=100", nil)
		s.setConfluenceAuth(req)
		resp, err := s.client.Do(req)
		if err != nil {
			return Result{Success: false, Output: err.Error()}, nil
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)

		var result struct {
			Results []struct {
				Title string `json:"title"`
				ID    string `json:"id"`
			} `json:"results"`
		}
		json.Unmarshal(body, &result)

		var sb strings.Builder
		for _, p := range result.Results {
			sb.WriteString(fmt.Sprintf("  %s (id=%s)\n", p.Title, p.ID))
		}
		return Result{Success: true, Output: sb.String()}, nil
	default:
		return Result{Success: false, Output: "list only supported for Confluence — git wikis: use 'ls' in the wiki repo"}, nil
	}
}

// diffPage compares a local source file with the wiki version.
func (s *WikiSyncSkill) diffPage(ctx context.Context, source, page string) (Result, error) {
	if source == "" || page == "" {
		return Result{Success: false, Output: "source and page required"}, nil
	}

	localContent, err := os.ReadFile(filepath.Join(s.repoRoot, source))
	if err != nil {
		return Result{Success: false, Output: "read source: " + err.Error()}, nil
	}

	// For git wikis: clone, read, diff
	tmpDir, err := os.MkdirTemp("", "neo-wiki-diff-*")
	if err != nil {
		return Result{Success: false, Output: "temp dir: " + err.Error()}, nil
	}
	defer os.RemoveAll(tmpDir)

	cloneCmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", s.wikiURL, tmpDir)
	if out, err := cloneCmd.CombinedOutput(); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("clone: %v\n%s", err, string(out))}, nil
	}

	wikiPath := filepath.Join(tmpDir, page+".md")
	wikiContent, err := os.ReadFile(wikiPath)
	if err != nil {
		return Result{Success: true, Output: fmt.Sprintf("page %s does not exist in wiki (new page)", page)}, nil
	}

	if string(localContent) == string(wikiContent) {
		return Result{Success: true, Output: "no differences"}, nil
	}

	// Write both to temp files for diff
	srcTmp := filepath.Join(tmpDir, "source.md")
	os.WriteFile(srcTmp, localContent, 0644)

	diffCmd := exec.CommandContext(ctx, "diff", "-u", wikiPath, srcTmp)
	out, _ := diffCmd.CombinedOutput()

	return Result{Success: true, Output: string(out)}, nil
}

// syncAll syncs multiple source→page mappings.
// mapping format: "source1:page1,source2:page2"
func (s *WikiSyncSkill) syncAll(ctx context.Context, mapping string) (Result, error) {
	if mapping == "" {
		return Result{Success: false, Output: "mapping required (format: source1:page1,source2:page2)"}, nil
	}

	var sb strings.Builder
	pairs := strings.Split(mapping, ",")
	for _, pair := range pairs {
		parts := strings.SplitN(strings.TrimSpace(pair), ":", 2)
		if len(parts) != 2 {
			sb.WriteString(fmt.Sprintf("  skip invalid: %s\n", pair))
			continue
		}
		source, page := parts[0], parts[1]
		result, err := s.pushPage(ctx, source, page)
		if err != nil {
			sb.WriteString(fmt.Sprintf("  ✗ %s → %s: %v\n", source, page, err))
		} else if result.Success {
			sb.WriteString(fmt.Sprintf("  ✓ %s → %s\n", source, page))
		} else {
			sb.WriteString(fmt.Sprintf("  ✗ %s → %s: %s\n", source, page, result.Output))
		}
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *WikiSyncSkill) setConfluenceAuth(req *http.Request) {
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	req.Header.Set("Accept", "application/json")
}
