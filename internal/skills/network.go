// Network skill — connectivity checks, port scanning, traceroute, HTTP probes.
// Used for firewall troubleshooting and network diagnostics.
package skills

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

type NetworkSkill struct {
	client *http.Client
}

func NewNetworkSkill() *NetworkSkill {
	return &NetworkSkill{
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *NetworkSkill) Name() string        { return "network" }
func (s *NetworkSkill) Description() string  { return "Network: TCP connect, HTTP probe, ping, traceroute, port scan, curl" }

func (s *NetworkSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "tcp":
		return s.tcpConnect(ctx, input["host"], input["port"])
	case "http":
		return s.httpProbe(ctx, input["url"])
	case "ping":
		return s.ping(ctx, input["host"])
	case "traceroute":
		return s.traceroute(ctx, input["host"])
	case "ports":
		return s.portScan(ctx, input["host"], input["ports"])
	case "curl":
		return s.curl(ctx, input["url"])
	default:
		return Result{Success: false, Output: "op must be: tcp, http, ping, traceroute, ports, curl"}, nil
	}
}

func (s *NetworkSkill) tcpConnect(ctx context.Context, host, port string) (Result, error) {
	if host == "" || port == "" {
		return Result{Success: false, Output: "host and port required"}, nil
	}
	addr := net.JoinHostPort(host, port)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s: CLOSED (%v)", addr, err)}, nil
	}
	conn.Close()
	return Result{Success: true, Output: fmt.Sprintf("%s: OPEN", addr)}, nil
}

func (s *NetworkSkill) httpProbe(ctx context.Context, url string) (Result, error) {
	if url == "" {
		return Result{Success: false, Output: "url required"}, nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	start := time.Now()
	resp, err := s.client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s: FAIL (%v) in %v", url, err, elapsed.Round(time.Millisecond))}, nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))

	return Result{
		Success: resp.StatusCode < 500,
		Output:  fmt.Sprintf("%s: HTTP %d in %v\nBody: %s", url, resp.StatusCode, elapsed.Round(time.Millisecond), string(body)),
		Data:    map[string]string{"status": fmt.Sprintf("%d", resp.StatusCode), "latency_ms": fmt.Sprintf("%d", elapsed.Milliseconds())},
	}, nil
}

func (s *NetworkSkill) ping(ctx context.Context, host string) (Result, error) {
	if host == "" {
		return Result{Success: false, Output: "host required"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ping", "-c", "3", "-W", "2", host)
	out, err := cmd.CombinedOutput()
	success := err == nil
	return Result{Success: success, Output: string(out)}, nil
}

func (s *NetworkSkill) traceroute(ctx context.Context, host string) (Result, error) {
	if host == "" {
		return Result{Success: false, Output: "host required"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "traceroute", "-m", "15", "-w", "2", host)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return Result{Success: false, Output: fmt.Sprintf("traceroute failed: %v", err)}, nil
	}
	return Result{Success: true, Output: string(out)}, nil
}

func (s *NetworkSkill) portScan(ctx context.Context, host, ports string) (Result, error) {
	if host == "" {
		return Result{Success: false, Output: "host required"}, nil
	}
	if ports == "" {
		// Common service ports
		ports = "22,80,443,3000,3100,3306,6333,8080,8082,8083,8084,8090,9090,9091,9100,11434"
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Port scan %s:\n", host))
	for _, port := range strings.Split(ports, ",") {
		port = strings.TrimSpace(port)
		addr := net.JoinHostPort(host, port)
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			sb.WriteString(fmt.Sprintf("  %-6s CLOSED\n", port))
		} else {
			conn.Close()
			sb.WriteString(fmt.Sprintf("  %-6s OPEN\n", port))
		}
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *NetworkSkill) curl(ctx context.Context, url string) (Result, error) {
	if url == "" {
		return Result{Success: false, Output: "url required"}, nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("HTTP %d\n", resp.StatusCode))
	for k, v := range resp.Header {
		sb.WriteString(fmt.Sprintf("%s: %s\n", k, strings.Join(v, ", ")))
	}
	sb.WriteString("\n")
	sb.WriteString(string(body))

	return Result{Success: resp.StatusCode < 500, Output: sb.String()}, nil
}
