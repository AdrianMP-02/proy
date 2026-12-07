#!/usr/bin/env bash
# Crea el entorno de la demo (docs/demo.tape) en un directorio TEMPORAL:
# tres repos git ficticios, un config.toml, y stubs de `gh` y `osv-scanner` para
# que la grabación no necesite red, cuenta de GitHub ni datos reales.
# Nunca toca repos reales: solo escribe dentro de $DEMO.
#
# Uso:  docs/demo-setup.sh [directorio]   (por defecto /tmp/proy-demo)
# Imprime el directorio creado. Requiere git y go. La compilación usa las cachés de Go
# del usuario (GOCACHE/GOMODCACHE): no se aíslan para no volver a descargar módulos.
set -euo pipefail

DEMO=${1:-/tmp/proy-demo}
SRC=$(cd "$(dirname "$0")/.." && pwd)

# Seguridad: solo se reutiliza un directorio que creó este mismo script.
if [ -e "$DEMO" ]; then
  [ -f "$DEMO/.proy-demo" ] || { echo "demo-setup: $DEMO exists and is not a proy demo directory" >&2; exit 1; }
  rm -rf "$DEMO"
fi
mkdir -p "$DEMO/repos" "$DEMO/bin" "$DEMO/gh"
touch "$DEMO/.proy-demo"

# Identidad y fechas fijas, solo para estos commits (ninguna config global).
export GIT_AUTHOR_NAME=Demo GIT_AUTHOR_EMAIL=demo@example.com
export GIT_COMMITTER_NAME=Demo GIT_COMMITTER_EMAIL=demo@example.com
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_DATE="2026-01-10T10:00:00Z" GIT_COMMITTER_DATE="2026-01-10T10:00:00Z"

mkrepo() { # nombre
  r="$DEMO/repos/$1"
  git init -q -b main "$r"
  git -C "$r" commit -q --allow-empty -m "initial commit"
  git -C "$r" remote add origin "https://github.com/demo/$1.git"
  git -C "$r" update-ref refs/remotes/origin/main HEAD
  git -C "$r" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main
  git -C "$r" branch -q --set-upstream-to=origin/main main
}

# web: un PR abierto, cambios sin commitear y una rama huérfana.
mkrepo web
git -C "$DEMO/repos/web" checkout -q -b feat/search
git -C "$DEMO/repos/web" commit -q --allow-empty -m "add search"
git -C "$DEMO/repos/web" update-ref refs/remotes/origin/feat/search HEAD
git -C "$DEMO/repos/web" branch -q --set-upstream-to=origin/feat/search feat/search
git -C "$DEMO/repos/web" commit -q --allow-empty -m "wip: search ui"
echo "todo" > "$DEMO/repos/web/notes.txt"
git -C "$DEMO/repos/web" branch spike/old-router main

# api: un PR fusionado cuya rama local sigue viva y una dependencia vulnerable.
mkrepo api
git -C "$DEMO/repos/api" checkout -q -b fix/typo
git -C "$DEMO/repos/api" commit -q --allow-empty -m "fix typo"
git -C "$DEMO/repos/api" rev-parse fix/typo > "$DEMO/gh/api.oid"
git -C "$DEMO/repos/api" checkout -q main
git -C "$DEMO/repos/api" merge -q --no-ff -m "Merge pull request #12 from demo/fix/typo" fix/typo
cat > "$DEMO/repos/api/package-lock.json" <<'JSON'
{"lockfileVersion":3,"packages":{"node_modules/lodash":{"version":"4.17.15"}}}
JSON
git -C "$DEMO/repos/api" add package-lock.json
git -C "$DEMO/repos/api" commit -q -m "chore: lockfile"
git -C "$DEMO/repos/api" update-ref refs/remotes/origin/main HEAD

# docs: un repo limpio y al día.
mkrepo docs

# Respuestas de gh por repo y estado.
cat > "$DEMO/gh/web.open.json" <<'JSON'
[{"number":7,"title":"Add search","url":"https://github.com/demo/web/pull/7","state":"OPEN","isDraft":false,"headRefName":"feat/search","baseRefName":"main","isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"}],"updatedAt":"2026-01-10T09:00:00Z"}]
JSON
printf '[{"number":12,"title":"Fix typo","url":"https://github.com/demo/api/pull/12","state":"MERGED","isDraft":false,"headRefName":"fix/typo","baseRefName":"main","isCrossRepository":false,"updatedAt":"2026-01-09T09:00:00Z","mergedAt":"2026-01-09T09:00:00Z","headRefOid":"%s"}]\n' \
  "$(cat "$DEMO/gh/api.oid")" > "$DEMO/gh/api.merged.json"

# STUB de gh: respuestas enlatadas, sin red.
cat > "$DEMO/bin/gh" <<'SH'
#!/bin/sh
d=$(dirname "$0")/../gh
case "$*" in
"api -i user")
  printf 'HTTP/2.0 200 OK\r\nX-Oauth-Scopes: repo, read:org\r\n\r\n{"login":"demo"}' ;;
"repo view"*) echo '{"visibility":"PUBLIC"}' ;;
"pr list"*)
  repo=${4##*/}; state=$6
  cat "$d/$repo.$state.json" 2>/dev/null || echo '[]' ;;
*) echo "demo gh stub: unsupported call" >&2; exit 1 ;;
esac
SH

# STUB de osv-scanner: informa de un aviso de lodash 4.17.15 (sin red).
cat > "$DEMO/bin/osv-scanner" <<'SH'
#!/bin/sh
[ "$1" = "--version" ] && { printf 'osv-scanner version: 2.7.1\nosv-scanner-scalibr version: 0.5.3\n'; exit 0; }
lock=
while [ $# -gt 0 ]; do [ "$1" = "-L" ] && lock=$2; shift; done
cat <<JSON
{"results":[{"source":{"path":"$lock","type":"lockfile"},"packages":[{"package":{"name":"lodash","version":"4.17.15","ecosystem":"npm"},
 "groups":[{"ids":["GHSA-35jh-r3h4-6jhm"],"max_severity":"7.2"}],
 "vulnerabilities":[{"id":"GHSA-35jh-r3h4-6jhm","affected":[{"package":{"name":"lodash"},"ranges":[{"events":[{"introduced":"0"},{"fixed":"4.17.21"}]}]}]}]}]}]}
JSON
exit 1
SH
chmod 755 "$DEMO/bin/gh" "$DEMO/bin/osv-scanner"

# La demo no ejecuta npm (necesitaría red): deps.outdated queda fuera del config.
cat > "$DEMO/config.toml" <<TOML
config_version = 1

[scan]
roots = ["$DEMO/repos"]

[doctor]
checks = ["git.branch.orphan", "git.branch.merged_pr_alive", "deps.vulnerable", "gh.auth.broad_scopes"]
TOML

# El binario de la demo se compila desde este árbol, dentro del directorio temporal.
(cd "$SRC" && go build -o "$DEMO/bin/proy" ./cmd/proy)

echo "$DEMO"
