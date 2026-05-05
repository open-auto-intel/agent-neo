# Deployment

## Homebrew
```
brew tap open-auto-intel/tap
brew install neo
```

## Go install
```
go install github.com/open-auto-intel/agent-neo/cmd/neo@latest
```

## Docker Compose
```
docker compose up
```
Pre-wired: Neo + Ollama + Qdrant + Prometheus + Grafana + Loki.

## Self-update
```
neo update              # go install @latest or git pull + rebuild
neo update --check      # check without installing
neo update --source     # git pull + make build
```

## Releases

GitHub Actions builds cross-platform binaries (linux/darwin × amd64/arm64) on every tag. Checksums included.
