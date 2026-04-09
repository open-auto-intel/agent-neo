// Browser skill — headless browser operations via chromedp (Go-native, no external dependency).
// Navigates URLs, takes screenshots, evaluates JS, checks page content.
// Used by frontend agent to validate UI after deploys.
package skills

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

type BrowserSkill struct {
	screenshotDir    string
	adminFingerprint string // injected into localStorage for API auth
}

func NewBrowserSkill(screenshotDir, adminFingerprint string) *BrowserSkill {
	if screenshotDir == "" {
		screenshotDir = "/tmp/neo-screenshots"
	}
	os.MkdirAll(screenshotDir, 0755)
	return &BrowserSkill{screenshotDir: screenshotDir, adminFingerprint: adminFingerprint}
}

func (s *BrowserSkill) Name() string       { return "browser" }
func (s *BrowserSkill) Description() string { return "Headless browser: navigate, screenshot, evaluate JS, check page content, extract text" }

func (s *BrowserSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	url := input["url"]
	if url == "" && op != "help" {
		return Result{Success: false, Output: "url required"}, nil
	}

	switch op {
	case "screenshot":
		return s.screenshot(ctx, url, input["selector"])
	case "content":
		return s.pageContent(ctx, url, input["selector"])
	case "title":
		return s.pageTitle(ctx, url)
	case "status":
		return s.pageStatus(ctx, url)
	case "evaluate":
		return s.evaluate(ctx, url, input["js"])
	case "links":
		return s.extractLinks(ctx, url)
	case "help":
		return Result{Success: true, Output: "ops: screenshot, content, title, status, evaluate, links"}, nil
	default:
		return Result{Success: false, Output: "op must be: screenshot, content, title, status, evaluate, links"}, nil
	}
}

func (s *BrowserSkill) screenshot(ctx context.Context, url, selector string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var buf []byte
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Sleep(2*time.Second), // wait for JS to render
	)

	if selector != "" {
		actions = append(actions, chromedp.Screenshot(selector, &buf, chromedp.NodeVisible))
	} else {
		actions = append(actions, chromedp.FullScreenshot(&buf, 90))
	}

	if err := chromedp.Run(taskCtx, actions...); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("screenshot failed: %v", err)}, nil
	}

	// Save to file
	filename := fmt.Sprintf("screenshot_%d.png", time.Now().Unix())
	path := filepath.Join(s.screenshotDir, filename)
	if err := os.WriteFile(path, buf, 0644); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("save failed: %v", err)}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Screenshot saved: %s (%d bytes)", path, len(buf)),
		Data: map[string]string{
			"path":   path,
			"size":   fmt.Sprintf("%d", len(buf)),
			"base64": base64.StdEncoding.EncodeToString(buf[:min(len(buf), 1000)]) + "...",
		},
	}, nil
}

func (s *BrowserSkill) pageContent(ctx context.Context, url, selector string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var content string
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Sleep(1*time.Second),
	)

	if selector != "" {
		actions = append(actions, chromedp.Text(selector, &content))
	} else {
		actions = append(actions, chromedp.Text("body", &content))
	}

	if err := chromedp.Run(taskCtx, actions...); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("content extraction failed: %v", err)}, nil
	}

	if len(content) > 5000 {
		content = content[:5000] + "\n... (truncated)"
	}

	return Result{Success: true, Output: content}, nil
}

func (s *BrowserSkill) pageTitle(ctx context.Context, url string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var title string
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Title(&title),
	)
	if err := chromedp.Run(taskCtx, actions...); err != nil {
		return Result{Success: false, Output: fmt.Sprintf("title failed: %v", err)}, nil
	}

	return Result{Success: true, Output: title}, nil
}

func (s *BrowserSkill) pageStatus(ctx context.Context, url string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var title string
	var bodyLen int
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Title(&title),
		chromedp.Evaluate(`document.body.innerText.length`, &bodyLen),
	)
	err := chromedp.Run(taskCtx, actions...)

	status := "OK"
	if err != nil {
		status = fmt.Sprintf("ERROR: %v", err)
	}

	return Result{
		Success: err == nil,
		Output:  fmt.Sprintf("URL: %s\nStatus: %s\nTitle: %s\nBody length: %d chars", url, status, title, bodyLen),
		Data:    map[string]string{"title": title, "body_length": fmt.Sprintf("%d", bodyLen)},
	}, nil
}

func (s *BrowserSkill) evaluate(ctx context.Context, url, js string) (Result, error) {
	if js == "" {
		return Result{Success: false, Output: "js expression required"}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var result interface{}
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Sleep(1*time.Second),
		chromedp.Evaluate(js, &result),
	)
	err := chromedp.Run(taskCtx, actions...)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("evaluate failed: %v", err)}, nil
	}

	return Result{Success: true, Output: fmt.Sprintf("%v", result)}, nil
}

func (s *BrowserSkill) extractLinks(ctx context.Context, url string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("no-sandbox", true),
	)

	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()

	taskCtx, taskCancel := chromedp.NewContext(allocCtx)
	defer taskCancel()

	var links []string
	actions := append(s.injectFingerprint(url),
		chromedp.WaitReady("body"),
		chromedp.Evaluate(`Array.from(document.querySelectorAll('a[href]')).map(a => a.href)`, &links),
	)
	err := chromedp.Run(taskCtx, actions...)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("links failed: %v", err)}, nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Links found: %d\n", len(links)))
	for i, l := range links {
		if i >= 50 {
			sb.WriteString(fmt.Sprintf("... and %d more\n", len(links)-50))
			break
		}
		sb.WriteString("  " + l + "\n")
	}

	return Result{Success: true, Output: sb.String(), Data: map[string]string{"count": fmt.Sprintf("%d", len(links))}}, nil
}

// injectFingerprint returns chromedp actions that set the device fingerprint
// in localStorage before the target page loads. Navigates to about:blank first
// to establish an origin, sets the fingerprint, then navigates to the real URL.
func (s *BrowserSkill) injectFingerprint(url string) []chromedp.Action {
	if s.adminFingerprint == "" {
		return []chromedp.Action{chromedp.Navigate(url)}
	}
	// Navigate to the target origin first (not the full path) to establish localStorage context,
	// then set the fingerprint, then navigate to the actual page.
	// Parse origin from URL: https://api.blackboxdelta.com/foo → https://api.blackboxdelta.com
	origin := url
	if idx := strings.Index(url, "://"); idx > 0 {
		rest := url[idx+3:]
		if slash := strings.IndexByte(rest, '/'); slash > 0 {
			origin = url[:idx+3+slash]
		}
	}
	js := fmt.Sprintf(`localStorage.setItem('bbdelta_device_id', '%s')`, s.adminFingerprint)
	return []chromedp.Action{
		chromedp.Navigate(origin),
		chromedp.WaitReady("body"),
		chromedp.Evaluate(js, nil),
		chromedp.Navigate(url),
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
