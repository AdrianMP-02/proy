# Contribuir a proy

`proy` es una CLI en Go que vigila el estado de tus repositorios git. **Nunca escribe en ellos**: es de solo lectura
por diseño.

## Requisitos

- Go (la versión de `go.mod`) y git >= 2.31.
- No hace falta instalar linters: `make` compila las herramientas fijadas en `devtools/go.mod`
  (`golangci-lint`, `gofumpt`, `govulncheck`) con `go tool`, sin tocar el sistema.

## Flujo de trabajo

```sh
make lint      # golangci-lint v2 (gosec, depguard, forbidigo...) y gofumpt
make test      # go test -race ./...
make cover     # cobertura de internal/ (objetivo >= 80 %)
make schema    # regenera schema/v1/*.json desde internal/report
make fmt       # aplica gofumpt
```

- Commits con [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `test:`, `docs:`...).
- Si cambias los tipos de `internal/report`, ejecuta `make schema` y commitea el diff de `schema/v1/`. Un test y el CI
  fallan si el esquema generado difiere del versionado. Solo se permiten cambios aditivos (MINOR); un cambio
  incompatible exige `schema/v2/` y un ADR nuevo.

## Reglas de arquitectura (las comprueba `depguard`)

- **Solo `internal/runner` importa `os/exec`.** Todo proceso hijo pasa por `runner.Runner`, que aplica la lista blanca de
  subcomandos, el entorno por lista blanca, el timeout y los límites de salida.
- `net/http` solo se permitirá en `internal/web` (fase 2). `proy` no hace peticiones HTTP propias.
- `internal/report` no importa otros paquetes de `internal/`.
- Todo texto que salga de `proy` pasa por `report.Sanitize`; el texto de terceros en la salida humana, por
  `report.TerminalSafe`.

## Tests

- Los tests **nunca** tocan repos reales: usan `t.TempDir()` y repos git temporales.
- Los tests de CLI usan [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript)
  (`cmd/proy/testdata/script/*.txtar`).

## Secretos: pre-commit opcional con gitleaks

El CI ejecuta `gitleaks` sobre todo el historial. Para detectarlos antes de commitear puedes activar el hook:

```sh
pipx install pre-commit   # o: pip install --user pre-commit
pre-commit install
```

El hook usa la configuración de `.pre-commit-config.yaml` (gitleaks fijado a una versión concreta). Es opcional: si no
lo instalas, el CI sigue protegiendo el repositorio.
