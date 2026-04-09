// Ollama skill — inspect Ollama instances, list models, check health, pull models.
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

type OllamaSkill struct {
	endpoints []string // e.g. ["http://localhost:11434"]
	client    *http.Client
}

func NewOllamaSkill(endpoints []string) *OllamaSkill {
	return &OllamaSkill{
		endpoints: endpoints,
		client:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *OllamaSkill) Name() string        { return "ollama" }
func (s *OllamaSkill) Description() string  { return "Ollama: list models, check health, running models, version across all endpoints" }

func (s *OllamaSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "models":
		return s.listModels(ctx)
	case "health":
		return s.healthCheck(ctx)
	case "running":
		return s.runningModels(ctx)
	case "version":
		return s.versions(ctx)
	default:
		return Result{Success: false, Output: "op must be: models, health, running, version"}, nil
	}
}

func (s *OllamaSkill) listModels(ctx context.Context) (Result, error) {
	var sb strings.Builder
	for _, ep := range s.endpoints {
		sb.WriteString(fmt.Sprintf("=== %s ===\n", ep))
		body, err := s.get(ctx, ep+"/api/tags")
		if err != nil {
			sb.WriteString(fmt.Sprintf("  UNREACHABLE: %v\n", err))
			continue
		}
		var resp struct {
			Models []struct {
				Name       string `json:"name"`
				Size       int64  `json:"size"`
				ModifiedAt string `json:"modified_at"`
			} `json:"models"`
		}
		json.Unmarshal(body, &resp)
		for _, m := range resp.Models {
			sizeMB := m.Size / 1024 / 1024
			sb.WriteString(fmt.Sprintf("  %-35s %6dMB  %s\n", m.Name, sizeMB, m.ModifiedAt[:10]))
		}
		if len(resp.Models) == 0 {
			sb.WriteString("  (no models)\n")
		}
	}
	return Result{Success: true, Output: sb.String()}, nil
}

func (s *OllamaSkill) healthCheck(ctx context.Context) (Result, error) {
	var sb strings.Builder
	allHealthy := true
	for _, ep := range s.endpoints {
		req, _ := http.NewRequestWithContext(ctx, "GET", ep+"/api/tags", nil)
		start := time.Now()
		resp, err := s.client.Do(req)
		latency := time.Since(start)
		if err != nil {
			sb.WriteString(fmt.Sprintf("  %s: DOWN (%v)\n", ep, err))
			allHealthy = false
			continue
		}
		resp.Body.Close()
		sb.WriteString(fmt.Sprintf("  %s: UP (%v)\n", ep, latency.Round(time.Millisecond)))
	}
	return Result{Success: allHealthy, Output: sb.String()}, nil
}

func (s *OllamaSkill) runningModels(ctx context.Context) (Result, error) {
	var sb strings.Builder
	for _, ep := range s.endpoints {
		body, err := s.get(ctx, ep+"/api/ps")
		if err != nil {
			sb.WriteString(fmt.Sprintf("%s: UNREACHABLE\n", ep))
			continue
		}
		var resp struct {
			Models []struct {
				Name    string `json:"name"`
				Size    int64  `json:"size"`
				SizeVRAM int64 `json:"size_vram"`
			} `json:"models"`
		}
		json.Unmarshal(body, &resp)
		sb.WriteString(fmt.Sprintf("=== %s (%d running) ===\n", ep, len(resp.Models)))
		for _, m := range resp.Models {
			vram := m.SizeVRAM / 1024 / 1024
			sb.WriteString(fmt.Sprintf("  %-35s VRAM=%dMB\n", m.Name, vram))
		}
	}
	return Result{Success: true, Output: sb.String()}, nil
}

func (s *OllamaSkill) versions(ctx context.Context) (Result, error) {
	var sb strings.Builder
	for _, ep := range s.endpoints {
		body, err := s.get(ctx, ep+"/api/version")
		if err != nil {
			sb.WriteString(fmt.Sprintf("  %s: UNREACHABLE\n", ep))
			continue
		}
		var resp struct {
			Version string `json:"version"`
		}
		json.Unmarshal(body, &resp)
		sb.WriteString(fmt.Sprintf("  %s: %s\n", ep, resp.Version))
	}
	return Result{Success: true, Output: sb.String()}, nil
}

func (s *OllamaSkill) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
