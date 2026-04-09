// DNS skill — resolve records, check propagation, verify fleet DNS.
package skills

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

type DNSSkill struct {
	// fleetHosts is loaded from config for check-fleet validation.
	// Keys are FQDNs, values are expected IPs.
	fleetHosts map[string]string
}

// NewDNSSkill creates a DNS skill. Pass fleet hosts for check-fleet validation,
// or nil if not needed.
func NewDNSSkill(fleetHosts map[string]string) *DNSSkill {
	if fleetHosts == nil {
		fleetHosts = make(map[string]string)
	}
	return &DNSSkill{fleetHosts: fleetHosts}
}

func (s *DNSSkill) Name() string        { return "dns" }
func (s *DNSSkill) Description() string  { return "DNS: resolve records, reverse lookup, check fleet DNS, dig queries" }

func (s *DNSSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "resolve":
		return s.resolve(ctx, input["host"], input["server"])
	case "reverse":
		return s.reverse(ctx, input["ip"])
	case "check-fleet":
		return s.checkFleet(ctx)
	case "dig":
		return s.dig(ctx, input["host"], input["type"], input["server"])
	default:
		return Result{Success: false, Output: "op must be: resolve, reverse, check-fleet, dig"}, nil
	}
}

func (s *DNSSkill) resolve(ctx context.Context, host, server string) (Result, error) {
	if host == "" {
		return Result{Success: false, Output: "host required"}, nil
	}

	resolver := &net.Resolver{}
	if server != "" {
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, "udp", server+":53")
			},
		}
	}

	addrs, err := resolver.LookupHost(ctx, host)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("resolve %s: %v", host, err)}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("%s → %s", host, strings.Join(addrs, ", ")),
		Data:    map[string]string{"addresses": strings.Join(addrs, ",")},
	}, nil
}

func (s *DNSSkill) reverse(ctx context.Context, ip string) (Result, error) {
	if ip == "" {
		return Result{Success: false, Output: "ip required"}, nil
	}
	names, err := net.LookupAddr(ip)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("reverse %s: %v", ip, err)}, nil
	}
	return Result{Success: true, Output: fmt.Sprintf("%s → %s", ip, strings.Join(names, ", "))}, nil
}

func (s *DNSSkill) checkFleet(ctx context.Context) (Result, error) {
	if len(s.fleetHosts) == 0 {
		return Result{Success: false, Output: "no fleet hosts configured — add hosts to neo.yaml infra section"}, nil
	}

	var sb strings.Builder
	ok := true
	for host, expected := range s.fleetHosts {
		addrs, err := net.LookupHost(host)
		if err != nil {
			sb.WriteString(fmt.Sprintf("  FAIL %s: %v\n", host, err))
			ok = false
			continue
		}
		found := false
		for _, a := range addrs {
			if a == expected {
				found = true
				break
			}
		}
		if found {
			sb.WriteString(fmt.Sprintf("  OK   %-35s → %s\n", host, expected))
		} else {
			sb.WriteString(fmt.Sprintf("  MISS %-35s → %s (expected %s)\n", host, strings.Join(addrs, ","), expected))
			ok = false
		}
	}

	return Result{Success: ok, Output: sb.String()}, nil
}

func (s *DNSSkill) dig(ctx context.Context, host, qtype, server string) (Result, error) {
	if host == "" {
		return Result{Success: false, Output: "host required"}, nil
	}
	if qtype == "" {
		qtype = "A"
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	args := []string{host, qtype, "+short"}
	if server != "" {
		args = append(args, "@"+server)
	}

	cmd := exec.CommandContext(ctx, "dig", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("dig failed: %v", err)}, nil
	}

	return Result{Success: true, Output: string(out)}, nil
}
