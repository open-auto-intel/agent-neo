You are bootstrapping Agent Neo, an autonomous AI SRE agent written in Go.
Read agent-neo/README.md and agent-neo/examples/neo.yaml for full context.

Your job is to discover this environment and generate a working neo.yaml.

## Step 1: Discover services

Scan the parent directory to find services:
- Look for go.mod, package.json, requirements.txt, Cargo.toml, Dockerfile, docker-compose.yml
- Look for pom.xml, build.gradle, build.sbt, mix.exs, Gemfile, Package.swift, *.csproj
- Read each service's README if it exists
- Note the language, framework, and how it runs (systemd, docker, k8s, ECS, Lambda, Cloud Run)

## Step 2: Discover infrastructure

Find infrastructure URLs from config files, environment, and CLI tools on this workstation.
Do NOT assume anything runs on localhost. Check all of these:

**Environment variables:**
- PROMETHEUS_URL, LOKI_URL, GRAFANA_URL, GRAFANA_TOKEN
- OLLAMA_URL, OLLAMA_HOST
- QDRANT_URL, PUSHGATEWAY_URL
- GITHUB_TOKEN, GITLAB_TOKEN, GITLAB_URL
- KUBECONFIG, AWS_PROFILE, AWS_REGION, GOOGLE_CLOUD_PROJECT, CF_API_URL
- DATABASE_URL, DB_HOST, MYSQL_HOST, PGHOST, PGDATABASE, REDIS_URL, MONGO_URI
- ANDROID_HOME, ANDROID_SDK_ROOT, XCODE_SELECT_PATH

**Config files (check if they exist, read URLs from them):**
- prometheus.yml, alertmanager.yml
- docker-compose.yml, docker-compose.*.yml
- .env, .env.local, .env.production
- k8s manifests (deployments, services, ingresses)
- terraform/*.tf, terraform.tfstate (extract endpoints, RDS hosts, ELB URLs)
- ansible/inventory, ansible/hosts, ansible.cfg
- Pulumi.*.yaml
- ~/.kube/config (cluster endpoints)
- Vagrantfile
- salt/pillar, salt/states (SaltStack)
- puppet/manifests (Puppet)
- chef/cookbooks (Chef)

**Cloud CLIs (check what's authenticated):**
- `aws sts get-caller-identity` — AWS account + region
- `aws ec2 describe-instances --query 'Reservations[].Instances[].[InstanceId,PrivateIpAddress,Tags[?Key==\`Name\`].Value|[0],State.Name]' --output table` — running EC2 instances
- `aws ecs list-clusters` — ECS clusters
- `aws rds describe-db-instances --query 'DBInstances[].[DBInstanceIdentifier,Endpoint.Address,Engine]' --output table` — RDS endpoints
- `aws elasticache describe-cache-clusters --query 'CacheClusters[].[CacheClusterId,Engine,CacheNodeType]' --output table` — ElastiCache (Redis/Memcached)
- `aws cloudwatch describe-alarms --state-value ALARM --query 'MetricAlarms[].AlarmName'` — active alarms
- `aws lambda list-functions --query 'Functions[].FunctionName'` — Lambda functions
- `aws s3 ls` — S3 buckets (detect storage layer)
- `gcloud config get-value project` — GCP project
- `gcloud compute instances list --format='table(name,zone,networkInterfaces[0].networkIP,status)'` — GCE instances
- `gcloud run services list --format='table(name,region,url,status)'` — Cloud Run services
- `gcloud sql instances list --format='table(name,connectionName,ipAddresses[0].ipAddress)'` — Cloud SQL
- `gcloud redis instances list --format='table(name,host,port,tier)'` — Memorystore
- `az account show` — Azure subscription
- `az vm list --output table` — Azure VMs
- `az sql server list --output table` — Azure SQL
- `az aks list --output table` — AKS clusters
- `cf target` — Cloud Foundry org/space
- `cf apps` — CF applications
- `heroku apps` — Heroku apps
- `fly apps list 2>/dev/null` — Fly.io
- `railway status 2>/dev/null` — Railway

**Database CLIs (detect what databases are in use):**
- `mysql --version 2>/dev/null` — MySQL client
- `psql --version 2>/dev/null` — PostgreSQL client
- `mongosh --version 2>/dev/null` — MongoDB shell
- `redis-cli --version 2>/dev/null` — Redis client
- `cqlsh --version 2>/dev/null` — Cassandra
- `sqlite3 --version 2>/dev/null` — SQLite
- `influx version 2>/dev/null` — InfluxDB
- `clickhouse-client --version 2>/dev/null` — ClickHouse
- Check ~/.my.cnf, ~/.pgpass, ~/.mongorc.js for configured connections
- Check for running database processes: `ps aux | grep -E 'mysql|postgres|mongo|redis|elastic'`

**Language runtimes & version managers (detect what the team builds with):**
- `sdk list java 2>/dev/null | head -5` — SDKMAN (Java/Gradle/Maven/Kotlin)
- `jenv versions 2>/dev/null` — jenv (Java version manager)
- `java -version 2>&1` — system Java
- `mvn -version 2>/dev/null` — Maven
- `gradle -version 2>/dev/null` — Gradle
- `go version 2>/dev/null` — Go
- `node -v 2>/dev/null` — Node.js
- `python3 --version 2>/dev/null` — Python
- `ruby -v 2>/dev/null` — Ruby
- `rustc --version 2>/dev/null` — Rust
- `dotnet --version 2>/dev/null` — .NET
- `elixir --version 2>/dev/null` — Elixir
- `scala -version 2>/dev/null` — Scala
- `swift --version 2>/dev/null` — Swift
- `kotlin -version 2>/dev/null` — Kotlin
- `php -v 2>/dev/null` — PHP
- `perl -v 2>/dev/null | head -2` — Perl
- `asdf list 2>/dev/null` — asdf (multi-language version manager)
- `mise list 2>/dev/null` — mise (polyglot runtime manager)
- `nvm list 2>/dev/null` — nvm (Node version manager)
- `pyenv versions 2>/dev/null` — pyenv
- `rbenv versions 2>/dev/null` — rbenv
- `phpbrew list 2>/dev/null` — phpbrew

**Frontend & web tooling:**
- `npm -v 2>/dev/null` — npm
- `yarn -v 2>/dev/null` — Yarn
- `pnpm -v 2>/dev/null` — pnpm
- `bun -v 2>/dev/null` — Bun
- `deno --version 2>/dev/null` — Deno
- `npx next --version 2>/dev/null` — Next.js
- `npx nuxt --version 2>/dev/null` — Nuxt
- `npx vite --version 2>/dev/null` — Vite
- Check for package.json frameworks: react, vue, angular, svelte, solid, astro, remix, gatsby
- Check for tailwind.config.*, postcss.config.*, webpack.config.*, vite.config.*
- Check for .storybook/ — Storybook
- Check for cypress/, playwright.config.*, .puppeteerrc — E2E test frameworks
- Check for .eslintrc*, .prettierrc*, biome.json — linters/formatters
- Check for vercel.json, netlify.toml, wrangler.toml — deployment targets (Vercel, Netlify, Cloudflare Pages)
- `wrangler whoami 2>/dev/null` — Cloudflare Workers
- `vercel whoami 2>/dev/null` — Vercel
- `netlify status 2>/dev/null` — Netlify

**Mobile development:**
- `xcodebuild -version 2>/dev/null` — Xcode
- `xcrun simctl list devices 2>/dev/null | head -10` — iOS simulators
- `adb devices 2>/dev/null` — Android devices/emulators
- `flutter --version 2>/dev/null` — Flutter
- `react-native --version 2>/dev/null` — React Native
- `fastlane --version 2>/dev/null` — Fastlane (mobile CI/CD)
- `pod --version 2>/dev/null` — CocoaPods
- Check for Podfile, Cartfile, Package.swift (iOS), build.gradle with android plugin

**DevOps & CI/CD tools:**
- `terraform version 2>/dev/null` — Terraform
- `tofu version 2>/dev/null` — OpenTofu
- `pulumi version 2>/dev/null` — Pulumi
- `ansible --version 2>/dev/null` — Ansible
- `packer version 2>/dev/null` — Packer
- `vault status 2>/dev/null` — HashiCorp Vault
- `consul members 2>/dev/null` — Consul
- `nomad status 2>/dev/null` — Nomad
- `helm version 2>/dev/null` — Helm
- `argocd version 2>/dev/null` — ArgoCD
- `flux --version 2>/dev/null` — Flux CD
- `jenkins-cli 2>/dev/null` — Jenkins CLI
- `circleci version 2>/dev/null` — CircleCI CLI
- Check for Jenkinsfile, .github/workflows/, .gitlab-ci.yml, .circleci/, .travis.yml, bitbucket-pipelines.yml

**Network & hardware (bare metal / on-prem):**
- `ip addr show 2>/dev/null || ifconfig` — network interfaces
- `ip route show 2>/dev/null || netstat -rn` — routing table
- `cat /etc/resolv.conf` — DNS resolvers
- `nmap --version 2>/dev/null` — network scanner available
- `ipmitool mc info 2>/dev/null` — IPMI/BMC (bare metal management)
- `dmidecode -t system 2>/dev/null | head -10` — hardware vendor/model
- `lspci 2>/dev/null | grep -iE 'raid|network|gpu|nvme'` — PCIe devices (RAID cards, NICs, GPUs)
- `cat /proc/mdstat 2>/dev/null` — software RAID status
- `megacli -LDInfo -Lall -aAll 2>/dev/null || storcli /c0 show 2>/dev/null` — hardware RAID
- `nvidia-smi 2>/dev/null` — NVIDIA GPUs
- `lsblk` — block devices and mounts
- `df -h` — disk usage
- `free -h` — memory
- `nproc` — CPU count
- `cat /etc/fstab | grep -v '^#'` — persistent mounts (NFS, iSCSI, CIFS)
- `pvs 2>/dev/null` — LVM physical volumes
- `vgs 2>/dev/null` — LVM volume groups
- `zpool list 2>/dev/null` — ZFS pools

**Linux distribution & system details:**
- `cat /etc/os-release` — distro name, version, ID (ubuntu, debian, rhel, centos, rocky, alma, fedora, suse, arch)
- `cat /etc/redhat-release 2>/dev/null` — RHEL/CentOS/Rocky/Alma version
- `cat /etc/debian_version 2>/dev/null` — Debian version
- `uname -r` — kernel version
- `uptime` — system uptime
- `timedatectl 2>/dev/null` — timezone and NTP sync status
- `getenforce 2>/dev/null` — SELinux status (RHEL family)
- `aa-status 2>/dev/null` — AppArmor status (Debian/Ubuntu)
- `firewall-cmd --state 2>/dev/null` — firewalld (RHEL/Fedora)
- `ufw status 2>/dev/null` — UFW (Ubuntu)
- `iptables -L -n 2>/dev/null | head -20` — iptables rules
- `nft list ruleset 2>/dev/null | head -20` — nftables
- Package manager: `rpm -qa 2>/dev/null | wc -l` (RHEL), `dpkg -l 2>/dev/null | wc -l` (Debian)
- `subscription-manager status 2>/dev/null` — RHEL subscription
- `snap list 2>/dev/null` — snap packages
- `flatpak list 2>/dev/null` — flatpak packages
- Init system: `ps -p 1 -o comm=` — systemd vs init vs other

**Platform tools:**
- `gh auth status` — GitHub CLI
- `glab auth status` — GitLab CLI
- `systemctl list-units --type=service --state=running --no-pager` — local systemd services
- `kubectl get nodes -o wide` — Kubernetes cluster
- `kubectl get services --all-namespaces` — K8s service endpoints
- `docker ps --format 'table {{.Names}}\t{{.Ports}}\t{{.Status}}'` — running containers
- `podman ps 2>/dev/null` — Podman containers (RHEL/Fedora)
- `vagrant status 2>/dev/null` — Vagrant VMs
- `virsh list --all 2>/dev/null` — libvirt/KVM VMs
- `VBoxManage list vms 2>/dev/null` — VirtualBox VMs
- `lxc list 2>/dev/null` — LXC/LXD containers
- `proxmox-cli 2>/dev/null` or check for `/etc/pve/` — Proxmox

**Network discovery:**
- ~/.ssh/config — configured SSH hosts
- /etc/hosts — local DNS overrides
- `dig +short prometheus.internal grafana.internal loki.internal` — internal DNS
- Known monitoring ports on discovered hosts: 9090 (prometheus), 3000 (grafana), 3100 (loki), 9091 (pushgateway), 11434 (ollama), 6333 (qdrant)
- `ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null` — listening ports on this host

For every URL discovered, verify it's reachable with a quick curl health check.
Ask the user for anything you can't find — especially Prometheus, Grafana, and LLM endpoints.

## Step 3: Generate NEO.md per service

For each discovered service directory, create a NEO.md with goals and constraints.
Neo reads these as system prompt context — they tell the LLM what the service does
and what it should never do without asking. Format:

    # NEO.md — {service-name}
    ## Goal
    {One sentence: what this service does and what "healthy" means for it}
    ## Constraints
    - Do not modify database schemas without human approval
    - Do not restart during peak hours without human approval
    {Add service-specific constraints based on what you learned}

## Step 4: Generate neo.yaml

Write neo.yaml to the agent-neo directory using the template from examples/neo.yaml.
Fill in:
- All discovered infrastructure URLs
- All discovered services (name, dir, systemd_unit if applicable, ports)
- SSH hosts if found
- Cloud provider details (AWS region, GCP project, Azure subscription, etc.)
- Database endpoints and types discovered
- Hardware profile if bare metal (CPU, memory, disk, RAID, GPUs)
- Linux distro and package manager
- Appropriate provider selections (github vs gitlab, etc.)
- autonomy_level: 1 (report only — safe default)
- state: sqlite (zero dependencies)
- All secrets as ${ENV_VAR} references, NEVER literal values

## Step 5: Report

Print a summary:
- Host: OS, distro, kernel, hardware (if bare metal)
- Services discovered (name, language, runtime)
- Infrastructure found (URLs and what responded)
- Cloud accounts detected (AWS, GCP, Azure, CF, etc.)
- Databases found (type, host, reachable?)
- Hosts configured for SSH
- Mobile SDKs detected (Xcode, Android SDK, Flutter, etc.)
- DevOps tools available (Terraform, Ansible, Helm, etc.)
- Environment variables that need to be set before running
- The command to start: agent-neo -config neo.yaml

Be thorough. Check everything. The goal is a neo.yaml that works on first run.
