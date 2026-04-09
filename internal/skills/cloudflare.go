// Cloudflare skill — inspect Cloudflare Pages deployments, DNS records, cache status.
// Used to verify frontend deploys and troubleshoot CDN issues.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type CloudflareSkill struct {
	apiToken  string
	accountID string
	client    *http.Client
}

func NewCloudflareSkill(apiToken, accountID string) *CloudflareSkill {
	return &CloudflareSkill{
		apiToken:  apiToken,
		accountID: accountID,
		client:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *CloudflareSkill) Name() string        { return "cloudflare" }
func (s *CloudflareSkill) Description() string  { return "Inspect Cloudflare: Pages deployments, DNS records, cache purge, zone status" }

func (s *CloudflareSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "deployments":
		return s.pagesDeployments(ctx, input["project"])
	case "dns":
		return s.dnsRecords(ctx, input["zone"])
	case "zones":
		return s.listZones(ctx)
	case "purge":
		return Result{Success: false, Output: "cache purge requires human approval — file an issue"}, nil
	default:
		return Result{Success: false, Output: "op must be: deployments, dns, zones, purge"}, nil
	}
}

func (s *CloudflareSkill) pagesDeployments(ctx context.Context, project string) (Result, error) {
	if project == "" {
		project = "blackboxdelta"
	}
	url := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/pages/projects/%s/deployments", s.accountID, project)
	body, err := s.cfGet(ctx, url)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	var resp struct {
		Result []struct {
			ID         string `json:"id"`
			URL        string `json:"url"`
			CreatedOn  string `json:"created_on"`
			LatestStage struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"latest_stage"`
		} `json:"result"`
	}
	json.Unmarshal(body, &resp)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Pages deployments for %s (%d):\n", project, len(resp.Result)))
	for i, d := range resp.Result {
		if i >= 10 {
			break
		}
		sb.WriteString(fmt.Sprintf("  %s %s/%s %s (%s)\n", d.ID[:8], d.LatestStage.Name, d.LatestStage.Status, d.URL, d.CreatedOn))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *CloudflareSkill) dnsRecords(ctx context.Context, zone string) (Result, error) {
	if zone == "" {
		return Result{Success: false, Output: "zone ID required"}, nil
	}
	url := fmt.Sprintf("https://api.cloudflare.com/client/v4/zones/%s/dns_records", zone)
	body, err := s.cfGet(ctx, url)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	var resp struct {
		Result []struct {
			Name    string `json:"name"`
			Type    string `json:"type"`
			Content string `json:"content"`
			Proxied bool   `json:"proxied"`
		} `json:"result"`
	}
	json.Unmarshal(body, &resp)

	var sb strings.Builder
	for _, r := range resp.Result {
		proxy := ""
		if r.Proxied {
			proxy = " [proxied]"
		}
		sb.WriteString(fmt.Sprintf("  %-40s %-6s %s%s\n", r.Name, r.Type, r.Content, proxy))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *CloudflareSkill) listZones(ctx context.Context) (Result, error) {
	body, err := s.cfGet(ctx, "https://api.cloudflare.com/client/v4/zones")
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	var resp struct {
		Result []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"result"`
	}
	json.Unmarshal(body, &resp)

	var sb strings.Builder
	for _, z := range resp.Result {
		sb.WriteString(fmt.Sprintf("  %s %s (%s)\n", z.ID, z.Name, z.Status))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *CloudflareSkill) cfGet(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.apiToken)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
