// Package config loads agent-neo configuration from YAML with environment variable overlay.
package config

import (
	"log"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Cfg is the top-level configuration for agent-neo.
type Cfg struct {
	// Agent identity
	Agent AgentCfg `yaml:"agent"`

	// LLM providers
	LLM LLMCfg `yaml:"llm"`

	// Tier scheduling
	Tiers TiersCfg `yaml:"tiers"`

	// Provider selection — which backend for each capability
	Providers ProviderCfg `yaml:"providers"`

	// Issue trackers
	GitLab GitLabCfg `yaml:"gitlab"`
	GitHub GitHubCfg `yaml:"github"`

	// Observability
	Prometheus PrometheusCfg `yaml:"prometheus"`
	Loki       LokiCfg       `yaml:"loki"`
	Grafana    GrafanaCfg    `yaml:"grafana"`

	// Notifications
	Pushover PushoverCfg `yaml:"pushover"`
	Webhook  WebhookCfg  `yaml:"webhook"`

	// Database (for state backend: mysql)
	Database DatabaseCfg `yaml:"database"`

	// Infrastructure — hosts Neo can SSH into
	Infra InfraCfg `yaml:"infra"`

	// Services to monitor
	Services []ServiceCfg `yaml:"services"`

	// Safety rules
	Safety SafetyCfg `yaml:"safety"`

	// Embeddings + vector store
	Embeddings EmbeddingsCfg `yaml:"embeddings"`
	Qdrant     QdrantCfg     `yaml:"qdrant"`
	Pushgateway PushgatewayCfg `yaml:"pushgateway"`
}

// AgentCfg controls agent identity and behavior.
type AgentCfg struct {
	Name          string `yaml:"name"`
	ListenAddr    string `yaml:"listen"`
	LogFile       string `yaml:"log_file"`
	AutonomyLevel int    `yaml:"autonomy_level"` // 0-5
	SweepInterval int    `yaml:"sweep_interval"` // seconds
	ServiceDirs   []string `yaml:"service_dirs"` // directories to scan for NEO.md files
}

// LLMCfg configures LLM providers.
type LLMCfg struct {
	Ollama OllamaCfg `yaml:"ollama"`
	Claude ClaudeCfg `yaml:"claude"`
}

// OllamaCfg configures the Ollama provider.
type OllamaCfg struct {
	URL       string `yaml:"url"`
	Model     string `yaml:"model"`      // T1 pre-screen model
	FullModel string `yaml:"full_model"` // T2 deep diagnosis model
}

// ClaudeCfg configures the Claude Code provider.
type ClaudeCfg struct {
	Enabled bool   `yaml:"enabled"`
	Path    string `yaml:"path"`
	Model   string `yaml:"model"`
}

// TiersCfg configures the tier scheduling.
type TiersCfg struct {
	T2 T2Cfg `yaml:"t2"`
	T3 T3Cfg `yaml:"t3"`
}

// T2Cfg configures Tier 2 deep investigation.
type T2Cfg struct {
	Enabled      bool   `yaml:"enabled"`
	Interval     int    `yaml:"interval"`      // seconds
	MaxIter      int    `yaml:"max_iterations"`
	Model        string `yaml:"model"`
}

// T3Cfg configures Tier 3 Claude Code review.
type T3Cfg struct {
	Enabled    bool    `yaml:"enabled"`
	Interval   int     `yaml:"interval"`       // seconds
	MaxBudget  float64 `yaml:"max_budget_usd"`
	Model      string  `yaml:"model"`
	AutoMerge  bool    `yaml:"auto_merge"`
}

// ProviderCfg selects which provider implementation to use for each capability.
type ProviderCfg struct {
	Deploy         string `yaml:"deploy"`          // gitlab_ci
	Notify         string `yaml:"notify"`          // pushover, webhook
	ObserveMetrics string `yaml:"observe_metrics"` // prometheus
	ObserveLogs    string `yaml:"observe_logs"`    // loki
	Issues         string `yaml:"issues"`          // gitlab, github
	Alerts         string `yaml:"alerts"`          // grafana
	State          string `yaml:"state"`           // sqlite, mysql
	Similarity     string `yaml:"similarity"`      // qdrant, none
}

// GitLabCfg configures GitLab integration.
type GitLabCfg struct {
	URL             string         `yaml:"url"`
	Token           string         `yaml:"token"`
	ProjectID       int            `yaml:"project_id"`
	Username        string         `yaml:"username"`
	TriggerToken    string         `yaml:"trigger_token"`
	ServiceProjects map[string]int `yaml:"service_projects"`
	// Claude's separate GitLab account (optional, for T3 attribution)
	ClaudeToken     string         `yaml:"claude_token"`
}

// GitHubCfg configures GitHub integration.
type GitHubCfg struct {
	Token string `yaml:"token"`
	Owner string `yaml:"owner"`
	Repo  string `yaml:"repo"`
}

// PrometheusCfg configures Prometheus integration.
type PrometheusCfg struct {
	URL     string        `yaml:"url"`
	Queries []PrometheusQuery `yaml:"queries"`
}

// PrometheusQuery is a user-defined Prometheus observation query.
type PrometheusQuery struct {
	Name           string  `yaml:"name"`
	Query          string  `yaml:"query"`
	ThresholdAbove float64 `yaml:"threshold_above"`
	ThresholdBelow float64 `yaml:"threshold_below"`
	Severity       string  `yaml:"severity"` // info, warn, critical
	Service        string  `yaml:"service"`
	Message        string  `yaml:"message"`
}

// LokiCfg configures Loki integration.
type LokiCfg struct {
	URL string `yaml:"url"`
}

// GrafanaCfg configures Grafana integration.
type GrafanaCfg struct {
	URL   string `yaml:"url"`
	Token string `yaml:"token"`
}

// PushoverCfg configures Pushover notifications.
type PushoverCfg struct {
	Token string `yaml:"token"`
	User  string `yaml:"user"`
}

// WebhookCfg configures generic webhook notifications (Slack-compatible).
type WebhookCfg struct {
	URL     string `yaml:"url"`
	Channel string `yaml:"channel"`
}

// DatabaseCfg configures the database connection.
type DatabaseCfg struct {
	Host string `yaml:"host"`
	Port string `yaml:"port"`
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
	Name string `yaml:"name"`
}

// InfraCfg configures infrastructure access.
type InfraCfg struct {
	SSHUser string            `yaml:"ssh_user"`
	SSHKey  string            `yaml:"ssh_key"`
	Hosts   map[string]string `yaml:"hosts"` // hostname → IP
}

// ServiceCfg describes a monitored service.
type ServiceCfg struct {
	Name        string   `yaml:"name"`
	Dir         string   `yaml:"dir"`
	SystemdUnit string   `yaml:"systemd_unit"`
	Ports       []int    `yaml:"ports"`
}

// SafetyCfg configures safety rules.
type SafetyCfg struct {
	HumanRequired SafetyRuleCfg `yaml:"human_required"`
	Autonomous    SafetyRuleCfg `yaml:"autonomous"`
}

// SafetyRuleCfg defines which services/actions fall into a safety category.
type SafetyRuleCfg struct {
	Services []string `yaml:"services"`
	Actions  []string `yaml:"actions"`
}

// EmbeddingsCfg configures the embedding service.
type EmbeddingsCfg struct {
	URL string `yaml:"url"`
}

// QdrantCfg configures the Qdrant vector store.
type QdrantCfg struct {
	URL string `yaml:"url"`
}

// PushgatewayCfg configures the Prometheus Pushgateway.
type PushgatewayCfg struct {
	URL string `yaml:"url"`
}

// Load reads configuration from a YAML file with environment variable overlay.
// If configPath is empty, it tries "neo.yaml" in the current directory.
func Load(configPath string) Cfg {
	if configPath == "" {
		configPath = "neo.yaml"
	}

	cfg := Cfg{
		Agent: AgentCfg{
			Name:          "neo",
			ListenAddr:    ":8084",
			AutonomyLevel: 1,
			SweepInterval: 300,
		},
		LLM: LLMCfg{
			Claude: ClaudeCfg{
				Path:  "claude",
				Model: "sonnet",
			},
		},
		Tiers: TiersCfg{
			T2: T2Cfg{Interval: 900, MaxIter: 15},
			T3: T3Cfg{Interval: 3600, MaxBudget: 5.0},
		},
		Providers: ProviderCfg{
			State: "sqlite",
		},
	}

	f, err := os.Open(configPath)
	if err != nil {
		log.Printf("WARN config => Load: %v (using defaults)", err)
		applyEnvOverrides(&cfg)
		return cfg
	}
	defer f.Close()

	if err := yaml.NewDecoder(f).Decode(&cfg); err != nil {
		log.Fatalf("config => Load: %v", err)
	}

	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	resolveAutonomy(&cfg)

	return cfg
}

func applyDefaults(cfg *Cfg) {
	if cfg.Agent.Name == "" {
		cfg.Agent.Name = "neo"
	}
	if cfg.Agent.ListenAddr == "" {
		cfg.Agent.ListenAddr = ":8084"
	}
	if cfg.Agent.SweepInterval <= 0 {
		cfg.Agent.SweepInterval = 300
	}
	if cfg.LLM.Claude.Path == "" {
		cfg.LLM.Claude.Path = "claude"
	}
	if cfg.LLM.Claude.Model == "" {
		cfg.LLM.Claude.Model = "sonnet"
	}
	if cfg.LLM.Ollama.FullModel == "" {
		cfg.LLM.Ollama.FullModel = cfg.LLM.Ollama.Model
	}
	if cfg.Tiers.T2.Interval <= 0 {
		cfg.Tiers.T2.Interval = 900
	}
	if cfg.Tiers.T2.MaxIter <= 0 {
		cfg.Tiers.T2.MaxIter = 15
	}
	if cfg.Tiers.T2.Model == "" {
		cfg.Tiers.T2.Model = cfg.LLM.Ollama.FullModel
	}
	if cfg.Tiers.T3.Interval <= 0 {
		cfg.Tiers.T3.Interval = 3600
	}
	if cfg.Tiers.T3.MaxBudget <= 0 {
		cfg.Tiers.T3.MaxBudget = 5.0
	}
	if cfg.Tiers.T3.Model == "" {
		cfg.Tiers.T3.Model = cfg.LLM.Claude.Model
	}
	if cfg.GitLab.Username == "" && cfg.GitLab.URL != "" {
		cfg.GitLab.Username = "agent-neo"
	}
	if cfg.Infra.SSHUser == "" {
		cfg.Infra.SSHUser = "neo"
	}
	if cfg.Providers.State == "" {
		cfg.Providers.State = "sqlite"
	}
	if cfg.Database.Port == "" {
		cfg.Database.Port = "3306"
	}
}

// applyEnvOverrides reads secrets from environment variables.
// Config values starting with "${" are treated as env var references.
func applyEnvOverrides(cfg *Cfg) {
	resolveEnv(&cfg.GitLab.URL)
	resolveEnv(&cfg.GitLab.Token)
	resolveEnv(&cfg.GitLab.TriggerToken)
	resolveEnv(&cfg.GitLab.ClaudeToken)
	resolveEnv(&cfg.GitHub.Token)
	resolveEnv(&cfg.Prometheus.URL)
	resolveEnv(&cfg.Loki.URL)
	resolveEnv(&cfg.Grafana.URL)
	resolveEnv(&cfg.Grafana.Token)
	resolveEnv(&cfg.Pushover.Token)
	resolveEnv(&cfg.Pushover.User)
	resolveEnv(&cfg.Webhook.URL)
	resolveEnv(&cfg.Database.Host)
	resolveEnv(&cfg.Database.User)
	resolveEnv(&cfg.Database.Pass)
	resolveEnv(&cfg.LLM.Ollama.URL)
	resolveEnv(&cfg.Embeddings.URL)
	resolveEnv(&cfg.Qdrant.URL)
	resolveEnv(&cfg.Pushgateway.URL)

	// Direct env overrides (highest priority)
	if v := os.Getenv("NEO_GITLAB_TOKEN"); v != "" {
		cfg.GitLab.Token = v
	}
	if v := os.Getenv("NEO_GITHUB_TOKEN"); v != "" {
		cfg.GitHub.Token = v
	}
	if v := os.Getenv("NEO_DB_PASS"); v != "" {
		cfg.Database.Pass = v
	}
	if v := os.Getenv("NEO_PUSHOVER_TOKEN"); v != "" {
		cfg.Pushover.Token = v
	}
	if v := os.Getenv("NEO_PUSHOVER_USER"); v != "" {
		cfg.Pushover.User = v
	}
	if v := os.Getenv("NEO_AUTONOMY_LEVEL"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Agent.AutonomyLevel = n
		}
	}
}

// resolveEnv resolves ${VAR} and ${VAR:-default} syntax in config strings.
func resolveEnv(s *string) {
	if s == nil || *s == "" {
		return
	}
	v := *s
	if !strings.HasPrefix(v, "${") {
		return
	}
	v = strings.TrimPrefix(v, "${")
	v = strings.TrimSuffix(v, "}")

	var envKey, fallback string
	if idx := strings.Index(v, ":-"); idx >= 0 {
		envKey = v[:idx]
		fallback = v[idx+2:]
	} else {
		envKey = v
	}

	if val := os.Getenv(envKey); val != "" {
		*s = val
	} else if fallback != "" {
		*s = fallback
	} else {
		*s = ""
	}
}

func resolveAutonomy(cfg *Cfg) {
	if cfg.Agent.AutonomyLevel < 0 {
		cfg.Agent.AutonomyLevel = 0
	}
	if cfg.Agent.AutonomyLevel > 5 {
		cfg.Agent.AutonomyLevel = 5
	}
	if cfg.Tiers.T3.AutoMerge && cfg.Agent.AutonomyLevel < 4 {
		cfg.Tiers.T3.AutoMerge = false
	}
}

// AutonomyName returns the human-readable autonomy level name.
func AutonomyName(level int) string {
	switch level {
	case 0:
		return "observe"
	case 1:
		return "report"
	case 2:
		return "investigate"
	case 3:
		return "propose"
	case 4:
		return "autonomous"
	case 5:
		return "deploy"
	default:
		return "unknown"
	}
}

// Git identity helpers — used by code agent and git operations.
func (c *Cfg) GitSSHCommand() string {
	if c.Infra.SSHKey != "" {
		return "ssh -i " + c.Infra.SSHKey + " -o StrictHostKeyChecking=no"
	}
	return ""
}
