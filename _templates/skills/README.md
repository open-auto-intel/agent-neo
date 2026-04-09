# Skill Templates

68 YAML skill templates organized by domain. `neo generate` compiles these into Go code.

```
_templates/skills/
├── cloud/              AWS, GCP, Azure, CloudWatch Logs, OpenStack, RunPod
├── collaboration/      Jira, Confluence, Slack, Wiki Sync
├── databases/          PostgreSQL, MySQL, Oracle, MongoDB, Redis, SQL Server
├── devops/             Terraform, Vault
├── dns/                NextDNS, DuckDNS
├── frontend/           Next.js, Puppeteer/Playwright
├── hardware/           Bare metal, BMC/iDRAC/iLO, NVIDIA GPU
├── integration/        MCP Bridge
├── llm-providers/      Ollama, OpenAI, Anthropic, HuggingFace, NVIDIA NIM,
│                       SambaNova, Mistral, GitHub Models, Cloudflare AI,
│                       Groq, Together AI, Fireworks, DeepSeek
├── messaging/          Kafka, RabbitMQ, ActiveMQ, NATS
├── mobile/             iOS (Xcode), Android
├── network/            pfSense, MikroTik, switches, SNMP, network diag,
│                       HTTP probe, SSL certs
├── observability/      Elasticsearch, Datadog, PagerDuty
├── storage/            iSCSI/FC/NVMe/ZFS/LVM/NAS (Synology/QNAP/TrueNAS), NFS
├── virtualization/     VMware vSphere, Docker, Kubernetes
├── web-servers/        Nginx, Apache, HAProxy, IIS, Traefik, Java/Spring Boot
└── windows/            Windows Server, .NET
```

## Adding a template

1. Create a YAML file in the appropriate subdirectory
2. Follow the format: `name`, `description`, `kind` (http/command/sql), `ops`
3. Run `neo generate` to produce Go code
4. `make build` to compile

See any existing template for the format.
