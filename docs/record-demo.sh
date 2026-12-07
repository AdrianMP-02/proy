#!/usr/bin/env bash
# Regenera docs/demo.gif. Requiere vhs (https://github.com/charmbracelet/vhs) y
# ttyd en el PATH, más git, go, jq y un Chromium/Chrome. Se puede ejecutar desde
# cualquier directorio; no instala nada y solo usa repos ficticios
# (docs/demo-setup.sh, en /tmp/proy-demo).
#
# Versiones con las que se grabó: vhs v2.0.0 (go install charm.land/vhs/v2@v2.0.0)
# y ttyd 1.7.7.
set -euo pipefail
cd "$(dirname "$0")/.."
for t in vhs ttyd git go jq; do
  command -v "$t" >/dev/null 2>&1 || { echo "record-demo: '$t' not found in PATH" >&2; exit 1; }
done
vhs docs/demo.tape
ls -l docs/demo.gif
