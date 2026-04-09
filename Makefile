.PHONY: build test lint clean docker install generate

generate:
	@echo "Generating skills from _templates/skills/*.yaml..."
	@go run ./cmd/neo-generate

build: generate
	go build -o neo ./cmd/neo/

test:
	go test ./...

lint:
	go vet ./...

clean:
	rm -f neo
	rm -f internal/skills/gen_*.go

docker: generate
	docker build -t neo .

install: generate
	go install ./cmd/neo/

help:
	@echo "Agent Neo — A.I. Recon"
	@echo ""
	@echo "Targets:"
	@echo "  generate - Generate skills from _templates/skills/*.yaml"
	@echo "  build    - Generate skills + build binary"
	@echo "  test     - Run all tests (including generated skill tests)"
	@echo "  lint     - Run go vet"
	@echo "  clean    - Remove binary + generated files"
	@echo "  docker   - Generate + build Docker image"
	@echo "  install  - Generate + install to GOPATH/bin"
