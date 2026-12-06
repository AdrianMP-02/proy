# Herramientas de desarrollo: se compilan desde devtools/go.mod (directivas
# `tool`, versiones fijadas), sin instalar nada en el sistema.
GOTOOL := go tool -modfile=devtools/go.mod

.PHONY: all build lint fmt test cover schema vuln verify demo

all: lint test build

build:
	go build -o bin/proy ./cmd/proy

lint:
	$(GOTOOL) golangci-lint run ./...
	@test -z "$$($(GOTOOL) gofumpt -l .)" || { echo "gofumpt: ficheros sin formatear:"; $(GOTOOL) gofumpt -l .; exit 1; }

fmt:
	$(GOTOOL) gofumpt -l -w .

test:
	go test -race ./...

# Cobertura de internal/ (objetivo >= 80 %).
cover:
	go test -race -coverpkg=./internal/... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

# Regenera schema/v1/*.json desde los tipos de internal/report.
schema:
	go run ./tools/genschema schema/v1

vuln:
	$(GOTOOL) govulncheck ./...

verify:
	go mod verify

# Marcador: el GIF se grabará en local con demo.tape (VHS) en el hito 6.
demo:
	@echo "demo: pendiente (hito 6: demo.tape con VHS)"
