// Package environment provides multi-environment awareness.
// Tracks what's deployed where (staging vs prod) and detects drift between environments.
package environment

import (
	"fmt"
	"strings"
	"time"
)

// Environment represents a deployment environment.
type Environment struct {
	Name     string            `yaml:"name"`     // production, staging, dev
	Type     string            `yaml:"type"`     // production, staging, development, testing
	Cluster  string            `yaml:"cluster"`  // k8s cluster, server group
	URL      string            `yaml:"url"`      // base URL
	Metadata map[string]string `yaml:"metadata"` // arbitrary env-specific data
}

// Deployment tracks what version is deployed where.
type Deployment struct {
	Service     string    `json:"service"`
	Environment string    `json:"environment"`
	Version     string    `json:"version"`    // git SHA, tag, image tag
	DeployedAt  time.Time `json:"deployed_at"`
	DeployedBy  string    `json:"deployed_by"` // human or CI
}

// Tracker tracks deployments across environments.
type Tracker struct {
	environments []Environment
	deployments  []Deployment
}

// NewTracker creates an environment tracker.
func NewTracker(envs []Environment) *Tracker {
	return &Tracker{environments: envs}
}

// RecordDeploy records a deployment event.
func (t *Tracker) RecordDeploy(d Deployment) {
	t.deployments = append(t.deployments, d)
}

// CurrentVersion returns the latest deployed version for a service in an environment.
func (t *Tracker) CurrentVersion(service, env string) string {
	var latest Deployment
	for _, d := range t.deployments {
		if d.Service == service && d.Environment == env {
			if d.DeployedAt.After(latest.DeployedAt) {
				latest = d
			}
		}
	}
	return latest.Version
}

// Drift detects services where staging and production are on different versions.
type Drift struct {
	Service         string `json:"service"`
	StagingVersion  string `json:"staging_version"`
	ProdVersion     string `json:"prod_version"`
	StagingDeployed time.Time `json:"staging_deployed"`
	ProdDeployed    time.Time `json:"prod_deployed"`
	DriftDays       int    `json:"drift_days"`
}

// DetectDrift finds services deployed to staging but not promoted to production.
func (t *Tracker) DetectDrift(stagingEnv, prodEnv string) []Drift {
	// Build current version map per env
	versions := make(map[string]map[string]Deployment) // service → env → latest deploy
	for _, d := range t.deployments {
		if versions[d.Service] == nil {
			versions[d.Service] = make(map[string]Deployment)
		}
		if d.DeployedAt.After(versions[d.Service][d.Environment].DeployedAt) {
			versions[d.Service][d.Environment] = d
		}
	}

	var drifts []Drift
	for service, envMap := range versions {
		staging, hasSt := envMap[stagingEnv]
		prod, hasProd := envMap[prodEnv]

		if hasSt && hasProd && staging.Version != prod.Version {
			drifts = append(drifts, Drift{
				Service:         service,
				StagingVersion:  staging.Version,
				ProdVersion:     prod.Version,
				StagingDeployed: staging.DeployedAt,
				ProdDeployed:    prod.DeployedAt,
				DriftDays:       int(staging.DeployedAt.Sub(prod.DeployedAt).Hours() / 24),
			})
		}

		if hasSt && !hasProd {
			drifts = append(drifts, Drift{
				Service:         service,
				StagingVersion:  staging.Version,
				ProdVersion:     "(not deployed)",
				StagingDeployed: staging.DeployedAt,
			})
		}
	}

	return drifts
}

// Format produces a drift report.
func FormatDrift(drifts []Drift) string {
	if len(drifts) == 0 {
		return "No environment drift detected."
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Environment Drift: %d services\n\n", len(drifts)))
	b.WriteString("| Service | Staging | Production | Drift |\n")
	b.WriteString("|---------|---------|------------|-------|\n")
	for _, d := range drifts {
		drift := ""
		if d.DriftDays > 0 {
			drift = fmt.Sprintf("%dd", d.DriftDays)
		}
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n",
			d.Service, shortVersion(d.StagingVersion), shortVersion(d.ProdVersion), drift))
	}
	return b.String()
}

func shortVersion(v string) string {
	if len(v) > 12 {
		return v[:12]
	}
	return v
}

var _ = strings.Contains // ensure import
