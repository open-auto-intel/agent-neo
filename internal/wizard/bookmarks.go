package wizard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// BookmarkMatch is a URL from browser bookmarks matching a known pattern.
type BookmarkMatch struct {
	URL     string
	Pattern string // "grafana", "prometheus", "jira", etc.
	Source  string // "chrome", "firefox", "safari"
}

// Known URL patterns to look for in bookmarks.
var knownPatterns = []struct {
	substr   string
	category string
}{
	{"grafana", "grafana"},
	{"prometheus", "prometheus"},
	{"jira.", "jira"},
	{"atlassian.net", "jira"},
	{"confluence", "confluence"},
	{"loki", "loki"},
	{"pagerduty", "pagerduty"},
	{"opsgenie", "opsgenie"},
	{"sentry.", "sentry"},
	{"datadog", "datadog"},
	{"linear.app", "linear"},
	{"notion.so", "notion"},
	{"gitlab.", "gitlab"},
	{"github.com", "github"},
}

func discoverBookmarks(r *DiscoveryResult, warn func(string)) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	var matches []BookmarkMatch

	switch runtime.GOOS {
	case "darwin":
		matches = append(matches, parseChromeBookmarks(filepath.Join(home, "Library/Application Support/Google/Chrome/Default/Bookmarks"), "chrome")...)
		matches = append(matches, parseSafariBookmarks(filepath.Join(home, "Library/Safari/Bookmarks.plist"))...)
		matches = append(matches, scanFirefoxProfiles(filepath.Join(home, "Library/Application Support/Firefox/Profiles"))...)
	case "linux":
		matches = append(matches, parseChromeBookmarks(filepath.Join(home, ".config/google-chrome/Default/Bookmarks"), "chrome")...)
		matches = append(matches, parseChromeBookmarks(filepath.Join(home, ".config/chromium/Default/Bookmarks"), "chromium")...)
		matches = append(matches, scanFirefoxProfiles(filepath.Join(home, ".mozilla/firefox"))...)
	case "windows":
		localAppData := os.Getenv("LOCALAPPDATA")
		if localAppData != "" {
			matches = append(matches, parseChromeBookmarks(filepath.Join(localAppData, "Google/Chrome/User Data/Default/Bookmarks"), "chrome")...)
		}
		appData := os.Getenv("APPDATA")
		if appData != "" {
			matches = append(matches, scanFirefoxProfiles(filepath.Join(appData, "Mozilla/Firefox/Profiles"))...)
		}
	}

	r.BookmarkURLs = matches
}

// parseChromeBookmarks reads Chrome/Chromium JSON bookmark file.
func parseChromeBookmarks(path, source string) []BookmarkMatch {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var bm struct {
		Roots map[string]json.RawMessage `json:"roots"`
	}
	if json.Unmarshal(data, &bm) != nil {
		return nil
	}

	var urls []string
	for _, raw := range bm.Roots {
		extractChromeURLs(raw, &urls)
	}

	return matchURLs(urls, source)
}

func extractChromeURLs(data json.RawMessage, urls *[]string) {
	var node struct {
		Type     string            `json:"type"`
		URL      string            `json:"url"`
		Children []json.RawMessage `json:"children"`
	}
	if json.Unmarshal(data, &node) != nil {
		return
	}

	if node.Type == "url" && node.URL != "" {
		*urls = append(*urls, node.URL)
	}
	for _, child := range node.Children {
		extractChromeURLs(child, urls)
	}
}

// parseSafariBookmarks uses plutil to convert plist to JSON on macOS.
func parseSafariBookmarks(path string) []BookmarkMatch {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}

	out, err := exec.Command("plutil", "-convert", "json", "-o", "-", path).Output()
	if err != nil {
		return nil
	}

	// Safari plist structure is different — extract all URLString fields
	var urls []string
	extractPlistURLs(out, &urls)
	return matchURLs(urls, "safari")
}

func extractPlistURLs(data []byte, urls *[]string) {
	// Brute-force: find all "URLString" values in the JSON
	var obj map[string]interface{}
	if json.Unmarshal(data, &obj) != nil {
		return
	}
	walkJSON(obj, urls)
}

func walkJSON(v interface{}, urls *[]string) {
	switch val := v.(type) {
	case map[string]interface{}:
		if u, ok := val["URLString"].(string); ok {
			*urls = append(*urls, u)
		}
		for _, child := range val {
			walkJSON(child, urls)
		}
	case []interface{}:
		for _, child := range val {
			walkJSON(child, urls)
		}
	}
}

// scanFirefoxProfiles finds Firefox profile dirs and reads bookmarks.
// Note: Firefox stores bookmarks in places.sqlite which may be locked.
// We fall back to reading bookmarkbackups/ JSON files instead.
func scanFirefoxProfiles(profilesDir string) []BookmarkMatch {
	entries, err := os.ReadDir(profilesDir)
	if err != nil {
		return nil
	}

	var matches []BookmarkMatch
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		// Look for bookmark backup JSON files (safer than SQLite which may be locked)
		backupDir := filepath.Join(profilesDir, entry.Name(), "bookmarkbackups")
		backups, err := os.ReadDir(backupDir)
		if err != nil {
			continue
		}
		// Use the most recent backup
		var latestBackup string
		for _, b := range backups {
			if strings.HasSuffix(b.Name(), ".jsonlz4") || strings.HasSuffix(b.Name(), ".json") {
				latestBackup = filepath.Join(backupDir, b.Name())
			}
		}
		if latestBackup != "" && strings.HasSuffix(latestBackup, ".json") {
			data, err := os.ReadFile(latestBackup)
			if err != nil {
				continue
			}
			var urls []string
			extractFirefoxURLs(data, &urls)
			matches = append(matches, matchURLs(urls, "firefox")...)
		}
	}
	return matches
}

func extractFirefoxURLs(data []byte, urls *[]string) {
	var node struct {
		URI      string            `json:"uri"`
		Children []json.RawMessage `json:"children"`
	}
	if json.Unmarshal(data, &node) != nil {
		return
	}
	if node.URI != "" && strings.HasPrefix(node.URI, "http") {
		*urls = append(*urls, node.URI)
	}
	for _, child := range node.Children {
		extractFirefoxURLs(child, urls)
	}
}

// matchURLs checks a list of URLs against known patterns.
func matchURLs(urls []string, source string) []BookmarkMatch {
	seen := make(map[string]bool)
	var matches []BookmarkMatch

	for _, url := range urls {
		lower := strings.ToLower(url)
		for _, pat := range knownPatterns {
			if strings.Contains(lower, pat.substr) && !seen[pat.category] {
				// Extract base URL (scheme + host)
				baseURL := extractBaseURL(url)
				matches = append(matches, BookmarkMatch{
					URL:     baseURL,
					Pattern: pat.category,
					Source:  source,
				})
				seen[pat.category] = true
				break
			}
		}
	}
	return matches
}

func extractBaseURL(url string) string {
	// Keep scheme + host, drop path
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(url, prefix) {
			rest := strings.TrimPrefix(url, prefix)
			if idx := strings.Index(rest, "/"); idx > 0 {
				return prefix + rest[:idx]
			}
			return url
		}
	}
	return url
}
