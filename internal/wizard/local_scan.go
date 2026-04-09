package wizard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LocalRepo is a git repo found on the local filesystem.
type LocalRepo struct {
	Name     string
	Path     string
	Language string
	Markers  []string // go.mod, Dockerfile, docker-compose.yml, etc.

	// Extracted infrastructure signals
	Databases    []string          // postgres, mysql, redis, mongo
	Queues       []string          // rabbitmq, kafka, nats
	InfraURLs    map[string]string // prometheus → http://..., grafana → http://...
	Ports        []int
	DeployMethod string // github-actions, gitlab-ci, dockerfile, k8s, docker-compose
	CIWorkflows  []string
	Dependencies []string // service names referenced in config
}

// ScanLocalRepos walks the filesystem looking for git repos and scans them deeply.
func ScanLocalRepos(startDir string, maxDepth int) []LocalRepo {
	var repos []LocalRepo
	seen := make(map[string]bool)

	// Walk from startDir, looking for .git directories
	filepath.Walk(startDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}

		// Skip deep nesting
		rel, _ := filepath.Rel(startDir, path)
		depth := strings.Count(rel, string(os.PathSeparator))
		if depth > maxDepth {
			return filepath.SkipDir
		}

		// Skip common non-project directories
		base := filepath.Base(path)
		if info.IsDir() && (base == "node_modules" || base == "vendor" || base == ".cache" || base == "__pycache__") {
			return filepath.SkipDir
		}

		if info.IsDir() && base == ".git" {
			repoDir := filepath.Dir(path)
			if seen[repoDir] {
				return filepath.SkipDir
			}
			seen[repoDir] = true

			repo := scanLocalRepo(repoDir)
			if len(repo.Markers) > 0 {
				repos = append(repos, repo)
			}
			return filepath.SkipDir
		}

		return nil
	})

	return repos
}

func scanLocalRepo(dir string) LocalRepo {
	repo := LocalRepo{
		Name:      filepath.Base(dir),
		Path:      dir,
		InfraURLs: make(map[string]string),
	}

	// Language detection
	langMarkers := map[string]string{
		"go.mod":           "Go",
		"package.json":     "Node.js",
		"requirements.txt": "Python",
		"pyproject.toml":   "Python",
		"Cargo.toml":       "Rust",
		"pom.xml":          "Java",
		"build.gradle":     "Java",
		"build.gradle.kts": "Kotlin",
		"mix.exs":          "Elixir",
		"Gemfile":          "Ruby",
		"Package.swift":    "Swift",
		"composer.json":    "PHP",
	}

	for marker, lang := range langMarkers {
		if fileExists(filepath.Join(dir, marker)) {
			repo.Markers = append(repo.Markers, marker)
			if repo.Language == "" {
				repo.Language = lang
			}
		}
	}

	// Infrastructure markers
	infraFiles := []string{"Dockerfile", "docker-compose.yml", "docker-compose.yaml", "Vagrantfile", "Procfile"}
	for _, f := range infraFiles {
		if fileExists(filepath.Join(dir, f)) {
			repo.Markers = append(repo.Markers, f)
		}
	}

	// Scan docker-compose for databases/queues/URLs
	for _, name := range []string{"docker-compose.yml", "docker-compose.yaml"} {
		content := readFileString(filepath.Join(dir, name))
		if content != "" {
			repo.DeployMethod = "docker-compose"
			dbs, queues, urls, ports := extractInfraFromCompose(content)
			repo.Databases = append(repo.Databases, dbs...)
			repo.Queues = append(repo.Queues, queues...)
			repo.Ports = append(repo.Ports, ports...)
			for k, v := range urls {
				repo.InfraURLs[k] = v
			}
		}
	}

	// Scan .env files for URLs
	for _, name := range []string{".env", ".env.example", ".env.sample", ".env.local"} {
		content := readFileString(filepath.Join(dir, name))
		if content != "" {
			urls := extractInfraFromEnv(content)
			for k, v := range urls {
				if _, exists := repo.InfraURLs[k]; !exists {
					repo.InfraURLs[k] = v
				}
			}
		}
	}

	// Detect CI/CD
	if dirExists(filepath.Join(dir, ".github", "workflows")) {
		repo.DeployMethod = "github-actions"
		entries, _ := os.ReadDir(filepath.Join(dir, ".github", "workflows"))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".yml") || strings.HasSuffix(e.Name(), ".yaml") {
				repo.CIWorkflows = append(repo.CIWorkflows, e.Name())
			}
		}
	}
	if fileExists(filepath.Join(dir, ".gitlab-ci.yml")) {
		repo.DeployMethod = "gitlab-ci"
	}
	if fileExists(filepath.Join(dir, "Jenkinsfile")) {
		repo.DeployMethod = "jenkins"
	}

	// Detect Kubernetes
	for _, kdir := range []string{"kubernetes", "k8s", "deploy", "manifests"} {
		if dirExists(filepath.Join(dir, kdir)) {
			repo.Markers = append(repo.Markers, kdir+"/")
			if repo.DeployMethod == "" {
				repo.DeployMethod = "kubernetes"
			}
		}
	}

	// Detect Terraform
	for _, tdir := range []string{"terraform", "infra", "infrastructure"} {
		if dirExists(filepath.Join(dir, tdir)) {
			repo.Markers = append(repo.Markers, tdir+"/")
			// Scan .tf files for resource types
			entries, _ := os.ReadDir(filepath.Join(dir, tdir))
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".tf") {
					content := readFileString(filepath.Join(dir, tdir, e.Name()))
					resources := extractInfraFromTerraform(content)
					for _, r := range resources {
						if isDatabase(r) {
							repo.Databases = appendUnique(repo.Databases, terraformResourceToType(r))
						}
					}
				}
			}
		}
	}

	// Scan Dockerfile for exposed ports
	content := readFileString(filepath.Join(dir, "Dockerfile"))
	if content != "" {
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(strings.ToUpper(line), "EXPOSE ") {
				portStr := strings.TrimPrefix(strings.ToUpper(line), "EXPOSE ")
				for _, p := range strings.Fields(portStr) {
					p = strings.Split(p, "/")[0] // strip /tcp, /udp
					var port int
					fmt.Sscanf(p, "%d", &port)
					if port > 0 {
						repo.Ports = append(repo.Ports, port)
					}
				}
			}
		}
	}

	return repo
}

// --- Extraction helpers (shared with GitHub scanner) ---

func extractInfraFromCompose(content string) (databases, queues []string, urls map[string]string, ports []int) {
	urls = make(map[string]string)
	lower := strings.ToLower(content)

	// Database images
	dbImages := map[string]string{
		"postgres":    "PostgreSQL",
		"mysql":       "MySQL",
		"mariadb":     "MariaDB",
		"mongo":       "MongoDB",
		"redis":       "Redis",
		"memcached":   "Memcached",
		"cassandra":   "Cassandra",
		"elasticsearch": "Elasticsearch",
		"clickhouse":  "ClickHouse",
		"influxdb":    "InfluxDB",
		"mssql":       "SQL Server",
		"oracle":      "Oracle",
		"cockroach":   "CockroachDB",
	}
	for image, name := range dbImages {
		if strings.Contains(lower, image) {
			databases = appendUnique(databases, name)
		}
	}

	// Queue images
	queueImages := map[string]string{
		"rabbitmq": "RabbitMQ",
		"kafka":    "Kafka",
		"nats":     "NATS",
		"activemq": "ActiveMQ",
		"pulsar":   "Pulsar",
	}
	for image, name := range queueImages {
		if strings.Contains(lower, image) {
			queues = appendUnique(queues, name)
		}
	}

	// Monitoring images → URLs
	monImages := map[string]struct{ name, port string }{
		"prom/prometheus": {"prometheus", "9090"},
		"grafana/grafana": {"grafana", "3000"},
		"grafana/loki":    {"loki", "3100"},
	}
	for image, info := range monImages {
		if strings.Contains(lower, image) {
			urls[info.name] = "http://localhost:" + info.port
		}
	}

	return
}

func extractInfraFromEnv(content string) map[string]string {
	urls := make(map[string]string)

	knownVars := map[string]string{
		"PROMETHEUS_URL": "prometheus",
		"GRAFANA_URL":    "grafana",
		"LOKI_URL":       "loki",
		"DATABASE_URL":   "database",
		"REDIS_URL":      "redis",
		"MONGO_URL":      "mongodb",
		"MONGO_URI":      "mongodb",
		"RABBITMQ_URL":   "rabbitmq",
		"KAFKA_BROKERS":  "kafka",
		"SENTRY_DSN":     "sentry",
		"DATADOG_API_KEY": "datadog",
	}

	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.Trim(strings.TrimSpace(parts[1]), `"'`)

		if category, ok := knownVars[key]; ok && val != "" {
			urls[category] = val
		}
	}

	return urls
}

func extractInfraFromTerraform(content string) []string {
	var resources []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "resource ") {
			// resource "aws_rds_instance" "main" {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				res := strings.Trim(parts[1], `"`)
				resources = append(resources, res)
			}
		}
	}
	return resources
}

func isDatabase(resource string) bool {
	dbResources := []string{"rds", "sql", "database", "elasticache", "memorystore", "documentdb", "dynamo", "cosmos", "redis"}
	lower := strings.ToLower(resource)
	for _, db := range dbResources {
		if strings.Contains(lower, db) {
			return true
		}
	}
	return false
}

func terraformResourceToType(resource string) string {
	mapping := map[string]string{
		"aws_rds":          "PostgreSQL/MySQL (RDS)",
		"aws_elasticache":  "Redis/Memcached (ElastiCache)",
		"aws_dynamodb":     "DynamoDB",
		"aws_documentdb":   "DocumentDB",
		"google_sql":       "Cloud SQL",
		"google_redis":     "Memorystore",
		"azurerm_postgresql": "Azure PostgreSQL",
		"azurerm_mysql":    "Azure MySQL",
		"azurerm_cosmosdb": "CosmosDB",
		"azurerm_redis":    "Azure Redis",
	}
	lower := strings.ToLower(resource)
	for prefix, name := range mapping {
		if strings.HasPrefix(lower, prefix) {
			return name
		}
	}
	return resource
}

// --- Utility ---

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func readFileString(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func appendUnique(slice []string, val string) []string {
	for _, s := range slice {
		if s == val {
			return slice
		}
	}
	return append(slice, val)
}
