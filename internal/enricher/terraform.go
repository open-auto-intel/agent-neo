// Terraform enricher — reads Terraform state to discover infrastructure entities
// and detect drift between desired and actual state.
package enricher

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/correlate"
)

// TerraformEnricher reads Terraform state for infrastructure entities.
type TerraformEnricher struct {
	dirs []string // directories containing Terraform configs
}

// NewTerraformEnricher creates a Terraform enricher.
func NewTerraformEnricher(dirs []string) *TerraformEnricher {
	return &TerraformEnricher{dirs: dirs}
}

func (e *TerraformEnricher) Name() string           { return "terraform" }
func (e *TerraformEnricher) Interval() time.Duration { return 6 * time.Hour }

func (e *TerraformEnricher) Enrich(ctx context.Context) (*EnrichmentResult, error) {
	var result EnrichmentResult

	for _, dir := range e.dirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}

		resources := e.readState(ctx, dir)
		for _, res := range resources {
			entity := correlate.Entity{
				ID:       "terraform:" + res.Type + "." + res.Name,
				Type:     terraformTypeToEntityType(res.Type),
				Name:     res.Name,
				Source:   "terraform",
				Metadata: res.Attributes,
				UpdatedAt: time.Now(),
			}

			// Extract dependencies from known Terraform resource types
			if deps := terraformDependencies(res.Type, res.Attributes); len(deps) > 0 {
				entity.Dependencies = deps
			}

			result.Entities = append(result.Entities, entity)
		}

		// Check for drift (terraform plan)
		drift := e.checkDrift(ctx, dir)
		if drift != "" {
			result.Changes = append(result.Changes, correlate.ChangeEvent{
				Time:    time.Now(),
				Type:    "drift",
				Service: dir,
				Source:  "terraform",
				Details: drift,
			})
		}
	}

	return &result, nil
}

type tfResource struct {
	Type       string
	Name       string
	Attributes map[string]string
}

func (e *TerraformEnricher) readState(ctx context.Context, dir string) []tfResource {
	// terraform show -json
	cmd := exec.CommandContext(ctx, "terraform", "show", "-json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		// Fall back to state list
		return e.readStateList(ctx, dir)
	}

	var state struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Type   string                 `json:"type"`
					Name   string                 `json:"name"`
					Values map[string]interface{} `json:"values"`
				} `json:"resources"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if json.Unmarshal(out, &state) != nil {
		return nil
	}

	var resources []tfResource
	for _, r := range state.Values.RootModule.Resources {
		attrs := make(map[string]string)
		for k, v := range r.Values {
			switch val := v.(type) {
			case string:
				attrs[k] = val
			case float64:
				attrs[k] = strings.TrimRight(strings.TrimRight(
					strings.Replace(json.Number(strings.TrimRight(
						strings.TrimRight(json.Number("").String(), "0"), ".")).String(), "", "", 1), "0"), ".")
			}
		}
		resources = append(resources, tfResource{Type: r.Type, Name: r.Name, Attributes: attrs})
	}
	return resources
}

func (e *TerraformEnricher) readStateList(ctx context.Context, dir string) []tfResource {
	cmd := exec.CommandContext(ctx, "terraform", "state", "list")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var resources []tfResource
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ".", 2)
		if len(parts) == 2 {
			resources = append(resources, tfResource{Type: parts[0], Name: parts[1]})
		}
	}
	return resources
}

func (e *TerraformEnricher) checkDrift(ctx context.Context, dir string) string {
	cmd := exec.CommandContext(ctx, "terraform", "plan", "-no-color", "-detailed-exitcode")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Exit code 2 = changes detected (drift)
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 2 {
			// Extract summary line
			lines := strings.Split(string(out), "\n")
			for _, line := range lines {
				if strings.Contains(line, "Plan:") {
					return strings.TrimSpace(line)
				}
			}
			return "drift detected"
		}
	}
	return "" // no drift
}

func terraformTypeToEntityType(tfType string) string {
	lower := strings.ToLower(tfType)
	switch {
	case strings.Contains(lower, "instance") || strings.Contains(lower, "vm"):
		return "host"
	case strings.Contains(lower, "rds") || strings.Contains(lower, "sql") || strings.Contains(lower, "database"):
		return "database"
	case strings.Contains(lower, "elasticache") || strings.Contains(lower, "redis") || strings.Contains(lower, "memorystore"):
		return "cache"
	case strings.Contains(lower, "security_group") || strings.Contains(lower, "nsg") || strings.Contains(lower, "firewall"):
		return "firewall_rule"
	case strings.Contains(lower, "vpc") || strings.Contains(lower, "vnet") || strings.Contains(lower, "network"):
		return "network"
	case strings.Contains(lower, "s3") || strings.Contains(lower, "storage") || strings.Contains(lower, "bucket"):
		return "storage"
	case strings.Contains(lower, "lambda") || strings.Contains(lower, "function"):
		return "function"
	case strings.Contains(lower, "lb") || strings.Contains(lower, "elb") || strings.Contains(lower, "alb"):
		return "load_balancer"
	case strings.Contains(lower, "route53") || strings.Contains(lower, "dns"):
		return "dns_record"
	default:
		return "infrastructure"
	}
}

func terraformDependencies(tfType string, attrs map[string]string) []string {
	var deps []string
	// RDS → VPC dependency
	if vpcID, ok := attrs["vpc_id"]; ok && vpcID != "" {
		deps = append(deps, "terraform:aws_vpc."+vpcID)
	}
	// Instance → subnet dependency
	if subnetID, ok := attrs["subnet_id"]; ok && subnetID != "" {
		deps = append(deps, "terraform:aws_subnet."+subnetID)
	}
	return deps
}
