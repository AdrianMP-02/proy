# proy

> Qué le pasa a tus repos, en un comando.

[English](README.md) · [Español](README.es.md)

[![CI](https://github.com/AdrianMP-02/proy/actions/workflows/ci.yml/badge.svg)](https://github.com/AdrianMP-02/proy/actions)
![Licencia](https://img.shields.io/badge/licencia-MIT-blue)
![Estado](https://img.shields.io/badge/estado-fase%201-orange)

<!-- GIF de demo: grabado con vhs desde docs/demo.tape (ver docs/record-demo.sh). -->
![Demo de proy](docs/demo.gif)

*La demo usa repositorios desechables creados por `docs/demo-setup.sh`, con sustitutos de `gh` y `osv-scanner` para
no necesitar red ni cuenta.*

## El problema

Con 5, 10 o 20 repos abiertos, saber «qué tengo pendiente» exige entrar en cada uno: `git status`,
`git branch -vv`, `gh pr list`, `npm outdated`... Se acumulan ramas huérfanas, ramas locales de PRs que ya se
fusionaron y dependencias vulnerables que nadie ha mirado. **proy** lo resume en un comando y lo devuelve en JSON
estable y versionado.

## Instalación

```sh
go install github.com/AdrianMP-02/proy/cmd/proy@latest
```

`go install` deja el binario en `$(go env GOBIN)`, o en `$(go env GOPATH)/bin` (normalmente `~/go/bin`) si `GOBIN`
no está definido. Si tu shell responde `proy: command not found`, añade ese directorio a tu `PATH`:

```sh
fish_add_path ~/go/bin                                   # fish
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.bashrc     # bash (en zsh, ~/.zshrc)
```

Requisitos:

- **Go** (la versión de `go.mod`) para instalarlo.
- **git >= 2.44** (obligatorio; proy lo comprueba al arrancar).
- [`gh`](https://cli.github.com), autenticado, **opcional**: sin él, los datos de PRs y los checks que los necesitan
  salen como no disponibles o `skipped`, nunca como «todo bien». El mínimo aceptado sin aviso es `repo` / `read:org` (más scopes de solo lectura); un token fine-grained de solo lectura también funciona, pero entonces `gh.auth.broad_scopes` sale como `skipped` porque no se pueden verificar sus scopes.
- [`osv-scanner`](https://google.github.io/osv-scanner/installation/) **>= 2.7.1**, opcional: activa
  `deps.vulnerable`. `npm` y `uv` también son opcionales (`deps.outdated`).

Linux y macOS están cubiertos por la CI. Windows aún no se prueba (fase 1.1).

```sh
proy --version
```

## Uso

```sh
proy status                  # estado git + PRs abiertos de todos tus repos
proy doctor                  # ramas huérfanas, PRs fusionados con rama viva, dependencias
proy status --json | jq .    # salida JSON con esquema versionado
proy doctor --fail-on high   # código de salida 1 si hay un hallazgo con severidad >= high
proy init > config.toml      # imprime una configuración inicial comentada (no escribe nada por sí mismo)
proy config show             # valor efectivo de cada ajuste y de dónde viene
```

Qué repos se escanean: `--root <dir>` (repetible), `--repo <dir>` (repetible) o el fichero de configuración de
abajo. Sin ninguna configuración, proy escanea el **directorio actual** (profundidad 3) y lo avisa por stderr.

Flags globales: `--config <fichero>` (env `PROY_CONFIG`), `--root`, `--repo`, `--offline` (env `PROY_OFFLINE`),
`--trust-repos` (env `PROY_TRUST_REPOS`), `--json`. `doctor` añade `--fail-on none|info|low|medium|high|critical`
(env `PROY_FAIL_ON`), `--show-excluded` (env `PROY_SHOW_EXCLUDED`) y `--no-exclusions` (env `PROY_NO_EXCLUSIONS`),
ver [Excluir hallazgos](#excluir-hallazgos). Precedencia: flags > variables `PROY_*` > fichero de configuración >
valores por defecto.

### Qué detecta `doctor`

| Check | Qué informa | Severidad |
|---|---|---|
| `git.branch.orphan` | Rama local sin upstream (o con upstream desaparecido), sin PR abierto ni fusionado, que no es la base de un PR abierto | `low` |
| `git.branch.merged_pr_alive` | Rama local cuyo PR ya se fusionó y que sigue existiendo en local (`medium` si tiene commits posteriores al merge) | `low` / `medium` |
| `deps.outdated` | Dependencias desactualizadas de npm (`package.json` + `package-lock.json`) y de Python (`.venv`, con `uv`); ver [Cómo leer `deps.outdated`](#cómo-leer-depsoutdated) | `info` (patch/minor), `low` (major) |
| `deps.vulnerable` | Vulnerabilidades conocidas en los lockfiles, mediante `osv-scanner` | la del aviso (`medium` si no trae) |
| `gh.auth.broad_scopes` | El token de `gh` tiene más scopes que el conjunto mínimo (nunca imprime el token) | `medium` |

Todo check que no puede ejecutarse dice por qué en `checks_run` (`ran`, `skipped` o `error`). `fix_hint` es solo
texto: **proy nunca lo ejecuta.**

Ejemplo (repos de demo):

```text
$ proy doctor
SEVERITY  CHECK                       REPO   SUBJECT                                                 MESSAGE                                                              FIX
high      deps.vulnerable             ~/api  lodash@4.17.15 GHSA-35jh-r3h4-6jhm [package-lock.json]  lodash 4.17.15 is affected by GHSA-35jh-r3h4-6jhm                    -
low       git.branch.merged_pr_alive  ~/api  fix/typo                                                PR #12 was merged but local branch 'fix/typo' still exists           git branch -d -- 'fix/typo'
low       git.branch.orphan           ~/web  spike/old-router                                        Local branch 'spike/old-router' has no upstream and no pull request  -
```

(La salida de proy está en inglés.)

### Salida JSON y esquema v1

`--json` escribe un único documento JSON en stdout (los avisos para personas van a stderr). El sobre es el mismo en
ambos comandos:

```json
{
  "schema_version": "1.1",
  "kind": "doctor",
  "generated_at": "2026-01-10T10:00:00Z",
  "tool": { "name": "proy", "version": "v0.1.0" },
  "offline": false,
  "repos": [],
  "checks_run": [{ "check": "git.branch.orphan", "status": "ran", "reason": null }],
  "summary": { "total": 3, "by_severity": { "critical": 0, "high": 1, "medium": 0, "low": 2, "info": 0 } },
  "findings": [],
  "excluded": []
}
```

`kind` es `status` o `doctor` (`proy config show --json` es un documento aparte, `kind` `config`, descrito en
[Inspeccionar la configuración](#inspeccionar-la-configuración-proy-config-show)); `status` lleva `repos[]` con rama, upstream, ahead/behind, contadores de cambios,
stash, último commit, remoto y `github` (estado y PRs abiertos) en lugar de `checks_run`, `summary` y `findings`.
`doctor` lleva además `excluded[]` (desde 1.1): los hallazgos retirados por una regla de exclusión, cada uno con la
regla que lo excluyó (`rule`, `reason`, `until`). `summary` y `findings` solo cuentan lo que **no** está excluido.
Los JSON Schema están en [`schema/v1/`](schema/v1/) (`status.schema.json`, `doctor.schema.json`, `config.schema.json`),
generados desde los tipos de Go con `make schema`.

**Compatibilidad:** `schema_version` es `MAJOR.MINOR`. El esquema v1 queda congelado con la versión 0.1.0: desde
entonces solo hay cambios aditivos (MINOR), y un cambio incompatible implica un nuevo `schema/v2/`. Algunos campos
son conjuntos abiertos (por ejemplo `github.status`): los consumidores deben tolerar valores desconocidos.

**Esquema 1.1:** `excluded[]` es el primer cambio MINOR (aditivo). Un documento 1.0 sigue validando contra el esquema
1.1, pero los esquemas son cerrados (`additionalProperties: false`), así que un documento 1.1 **no** valida contra una
copia local del esquema 1.0: valida con el esquema de la versión que indica `schema_version`. El documento nuevo
`config` (`config.schema.json`) también es aditivo: sale solo del subcomando nuevo `config show` y no cambia ningún
esquema existente. Lee `kind` antes de interpretar un documento.

### Códigos de salida

| Código | Significado |
|---|---|
| `0` | Todo procesado; en `doctor`, ningún hallazgo con severidad >= `--fail-on` (por defecto `none`) |
| `1` | `doctor`: al menos un hallazgo con severidad >= `--fail-on` |
| `2` | Error de uso o de configuración (también: git ausente o anterior a 2.44) |
| `3` | Parcial: algún repo o check terminó en `error` (o faltan datos de PRs), pero la salida es válida |
| `4` | Fallo total: no se pudo procesar ningún repositorio |
| `130` | Interrumpido (SIGINT, SIGTERM, SIGHUP) |

Si se dan varios, gana el de mayor prioridad: `2` > `4` > `3` > `1` > `0`.

### Configuración

`config.toml` se lee de `$XDG_CONFIG_HOME/proy/config.toml` (o `~/.config/proy/config.toml`), o de
`--config` / `PROY_CONFIG`. Las claves desconocidas son un error (así nadie pega un `token = ...` creyendo que se
usa: proy nunca lee credenciales de este fichero). Los valores siguientes son los de por defecto salvo que se indique
otra cosa.

#### Configuración inicial: `proy init`

`proy init` imprime una plantilla comentada de `config.toml` por **stdout** y sale con 0. No crea ni modifica ningún
fichero, no lanza procesos ni usa la red: proy sigue sin escribir nada en disco. Guarda tú la salida, por ejemplo
`proy init > ~/.config/proy/config.toml` (crea antes el directorio). El fichero se lee de
`$XDG_CONFIG_HOME/proy/config.toml` cuando `XDG_CONFIG_HOME` es una ruta absoluta y de
`~/.config/proy/config.toml` en caso contrario (también en macOS). `init` no acepta argumentos y rechaza `--json`,
`--config`, `--root`, `--repo`, `--offline` y `--trust-repos` con código de salida 2. Si no hay configuración,
`status` y `doctor` terminan su aviso con `hint: run "proy init" to print a starter config` (por stderr).

```toml
config_version = 1
offline = false

[scan]
roots = ["~/projects"]          # por defecto: [] (entonces: el directorio actual)
max_depth = 3
follow_symlinks = false         # true se rechaza en la fase 1: los symlinks nunca se siguen
exclude = ["**/node_modules", "**/.venv", "**/vendor", "**/target", "**/.cache"]
repos = ["~/dotfiles"]          # repos sueltos fuera de las raíces (por defecto: [])
ignore = ["~/projects/archive/**"]  # por defecto: []

[github]
enabled = true                  # false: nunca se invoca gh
host = "github.com"
# Un PR cuya rama de cabeza case con alguno de estos globs no puede ser base de una pila.
long_lived_branches = ["main", "master", "develop", "dev", "staging", "release/*", "hotfix/*"]

[deps]
trusted_repos = []              # repos donde puede ejecutarse el intérprete del .venv (ver Privacidad)
osv = "auto"                    # auto | online | offline | off
osv_allow_private = []          # repos privados a los que se permite consultar api.osv.dev

[doctor]
checks = ["git.branch.orphan", "git.branch.merged_pr_alive", "deps.outdated", "deps.vulnerable", "gh.auth.broad_scopes"]
fail_on = "none"                # none | info | low | medium | high | critical
timeout_seconds = 60            # por comando externo

# Silenciar hallazgos conocidos (ver «Excluir hallazgos»); por defecto ninguno.
# [[doctor.exclusions]]
# check  = "deps.outdated"
# repo   = "~/projects/admin"
# subject = "npm:typescript"
# reason = "TS7 aplazado"
# until  = 2027-01-09
```

#### Inspeccionar la configuración: `proy config show`

`proy config show` imprime el valor **efectivo** de cada ajuste y de dónde viene, con la misma precedencia que el resto
de comandos (flags > variables `PROY_*` > fichero de configuración > valores por defecto). Es de solo lectura: no
lanza procesos, no usa la red y no escribe nada, así que funciona incluso sin `git`. Las credenciales y cualquier otra
variable de entorno no aparecen nunca en su salida: solo se miran las variables `PROY_*` que proy reconoce.

```
$ PROY_OFFLINE=1 proy config show --root ~/code
config file: ~/.config/proy/config.toml (default path)
config_version          = 1                    (file)
doctor.fail_on          = "high"               (file)
offline                 = true                 (env PROY_OFFLINE)
scan.roots              = ["~/code"]           (flag --root)
trust_repos             = false                (default)
...
```

Los orígenes son `default`, `file`, `env` (con el nombre de la variable) y `flag` (con el nombre del flag). Una clave
presente en el fichero tiene origen `file` aunque valga lo mismo que el valor por defecto. Los valores se muestran ya
normalizados (rutas bajo tu directorio personal como `~/…`). La primera línea dice qué fichero se cargó (`default
path`, `flag --config`, `env PROY_CONFIG`) o `none`. Tras los ajustes se listan las reglas `[[doctor.exclusions]]`,
vigentes y caducadas. `config show` solo acepta los flags globales: **un `--fail-on` pasado a `doctor` sustituye a
`doctor.fail_on` en esa ejecución** y `config show` no puede saberlo, así que `doctor.fail_on` nunca muestra el origen
`flag`. `PROY_SHOW_EXCLUDED`, `PROY_NO_EXCLUSIONS` y `PROY_NO_COMPACT` son opciones de presentación de `doctor`, no
ajustes, y no se listan. Una configuración inválida da el mismo error y el código 2 que `status` y `doctor`, sin
salida parcial.

Con `--json` el documento tiene `kind` `config` y su propio esquema, `schema/v1/config.schema.json`: `config_file`
(`path`, `source`: `default_path`, `flag`, `env` o `none`), `settings[]` (`key`, `value`, `origin`, `origin_detail`) y
`exclusions[]`. `value` es un booleano, un entero, una cadena o una lista de cadenas; `origin` es un conjunto abierto
(valores documentados: `default`, `file`, `env`, `flag`) y `origin_detail` es la ruta del fichero, la variable o el
flag (`null` para `default`). No lleva el campo `offline` del sobre de status/doctor: el `offline` efectivo es un
ajuste más. Los repos resueltos todavía no se listan.

#### Excluir hallazgos

`[[doctor.exclusions]]` silencia **hallazgos concretos** de `proy doctor` (para silenciar un check entero usa
`[doctor] checks`; para dejar repos fuera, `[scan] ignore`). Los excluidos no cuentan para `--fail-on` (código `1`)
ni para `summary`, pero **nunca desaparecen en silencio**: salen en `excluded[]` del JSON, en la tabla `EXCLUDED`
(`--show-excluded` los lista todos; los `high` y `critical` se listan siempre) y el recuento se imprime tras la tabla
de hallazgos. Las reglas solo salen del fichero de configuración (ninguna variable ni flag añade reglas) y solo
afectan a `doctor`; `status` las ignora.

| Clave | Obligatoria | Significado |
|---|---|---|
| `check` | sí | Id exacto del check (sin comodines). |
| `repo` | no (sí en `deps.vulnerable`) | Glob de ruta, mismo tratamiento que `trusted_repos`; se compara con la ruta canónica del repo. No se admite en `gh.auth.*` (checks globales). |
| `subject` | no (sí en `deps.vulnerable`) | Glob sobre el `subject` del hallazgo. **`/` no es separador**: `*` y `**` casan cualquier cosa, también `/`. Funcionan `?`, `[...]`, `{a,b}` y el escape `\`. |
| `reason` | sí | Motivo (1-200 caracteres, sin caracteres de control). Se muestra en la salida. |
| `until` | no (sí en `deps.vulnerable` y `gh.auth.broad_scopes`) | Fecha local TOML **sin comillas** (`2027-01-09`): último día de vigencia, inclusive, comparado en **UTC** (la regla caduca al terminar el día UTC). Una cadena, una fecha con hora o una hora es un error. |

Formato del subject: `deps.outdated` es `npm:<paquete>` o `pypi:<paquete>` (`npm:@types/*` casa todos los paquetes
`@types/...`); `deps.vulnerable` es `<paquete>@<versión> <aviso> [<lockfile>]`; `gh.auth.broad_scopes` es `scopes`.
Para casar los corchetes literales de un lockfile hay que escaparlos: en TOML con comillas simples
`'lodash@4.17.20 GHSA-35jh-r3h4-6jhm \[frontend/package-lock.json\]'` (con comillas dobles la barra se duplica:
`"\\["`).

- **`deps.vulnerable`** (puede ser `high`/`critical`): `repo` y `until` (como mucho 366 días desde hoy, UTC) son
  obligatorios y `subject` debe fijar **el paquete y el id del aviso literalmente**: `"lodash@* GHSA-35jh-r3h4-6jhm **"`
  o `"@types/node@* CVE-2024-12345 **"`. Solo la versión y el lockfile admiten comodines. En las reglas de `deps.vulnerable`, `repo` no admite llaves ni
  corchetes (`{`, `}`, `[`): una alternancia como `{/**,/b}` puede casar cualquier ruta, y `repo` necesita al menos un
  componente de ruta literal. Prefijos de aviso admitidos:
  `GHSA-`, `CVE-`, `PYSEC-`, `OSV-`, `GO-`, `RUSTSEC-`; cualquier otro es un error de configuración (código 2).
- **`gh.auth.broad_scopes`**: `until` es obligatorio y como mucho a 366 días, para revisar la aceptación al menos una
  vez al año.
- **Control en ejecución:** un hallazgo `high`/`critical` solo lo excluye una regla con `subject` estricto y `until`,
  sea cual sea su `check`. Si no, se queda en `findings`, cuenta para `--fail-on` y stderr dice
  `warning: exclusion #K cannot exclude high/critical finding <id>: rule lacks subject/until`.
- Una regla caducada no es un error: sus hallazgos vuelven y stderr lo avisa. `notice: exclusion #K (check) matched
  no finding` ayuda a limpiar reglas obsoletas. `#K` es la posición de la regla en el fichero, desde 1 (el mismo número
  que `excluded[].exclusion.rule` y la columna `RULE`).
- Cada ejecución con una exclusión `high`/`critical` imprime en stderr
  `warning: N high/critical finding(s) excluded by configuration`. `--no-exclusions` ignora todas las reglas en esa
  ejecución: úsalo para auditar.

**En CI, no cargues `--config` desde un repo no confiable** (por ejemplo, el checkout de un pull request externo): eso
deja que el propio repo decida qué vulnerabilidades suyas se ocultan. Toma la configuración con exclusiones de un
origen que controles (rama protegida, secreto del pipeline o un repo de configuración aparte) y ejecuta con
`--no-exclusions` en los pull requests de terceros.

## Privacidad

`proy` nunca escribe en tus repositorios y nunca instala ni sincroniza las dependencias de un repositorio (ni
`npm install`, ni `uv sync`, ni `pip install`...). No tiene telemetría propia, pero las herramientas externas que
maneja (`gh`, `osv-scanner`, `npm`, `uv`) usan la red y pueden enviar datos a terceros:

| Check | Qué sale de tu máquina | A quién |
|---|---|---|
| `deps.vulnerable` (online) | ecosistema, nombre y versión de las dependencias de tus lockfiles | `api.osv.dev`, mediante el binario externo `osv-scanner` |
| `status` y `doctor` (pull requests) | el `owner/repo` de cada repositorio con remoto de GitHub (`gh pr list`; `doctor` también pide los PRs fusionados) | `api.github.com` (o tu `[github] host`), mediante `gh` |
| `gh.auth.broad_scopes` | tus credenciales de `gh`, para leer los scopes del token (`gh api user`) | `api.github.com`, mediante `gh` |
| `deps.vulnerable` (visibilidad del repo) | el `owner/repo` del repositorio (`gh repo view`) | `api.github.com`, mediante `gh` |
| `deps.vulnerable` (`osv = "offline"`) | nada de tus paquetes; descarga las bases de datos de vulnerabilidades de OSV por ecosistema y las guarda en caché local | almacén de bases de OSV, mediante `osv-scanner` |
| `deps.outdated` (npm) | nombres de paquetes de `package.json` | `registry.npmjs.org`, mediante `npm` |
| `deps.outdated` (Python) | nombres de paquetes instalados en el `.venv` del repositorio | `pypi.org`, mediante `uv` |

Cómo se limita:

- **Los repositorios privados son opt-in.** Con `[deps] osv = "auto"` (por defecto) o `"online"`, `osv-scanner` solo
  consulta `api.osv.dev` para repositorios públicos o sin ningún remoto. Si el repositorio es privado, o no se puede
  determinar su visibilidad, `deps.vulnerable` queda `skipped` hasta que lo incluyas en `[deps] osv_allow_private`.
  `"online"` se comporta como `"auto"` en esta versión: nunca se salta `osv_allow_private`.
- `--offline` desactiva todos los checks y consultas que usan la red: ninguna llamada a `gh` (y por tanto sin datos de PRs) ni `deps.*`.
- `[github] enabled = false` impide que proy invoque `gh`.
- `[deps] osv = "off"` desactiva `deps.vulnerable`; `osv = "offline"` usa las bases de datos locales de
  `osv-scanner` (las descarga por ecosistema, sin enviar nombres de paquetes).
- `deps.outdated` de Python ejecuta el intérprete del `.venv` del repositorio, así que solo corre en repositorios de
  confianza: `[deps] trusted_repos = ["~/projects/api"]` o `--trust-repos`.
- `npm outdated` se ejecuta sobre una copia temporal de `package.json` y `package-lock.json` (con su propia caché
  temporal de npm): el `.npmrc` del repositorio nunca se lee y solo se contacta con el registro público de npm. `uv`
  también usa una caché temporal. Los lockfiles se copian a un directorio temporal antes de que `osv-scanner` los lea.
- `osv-scanner` recibe solo lockfiles explícitos (`-L`), una configuración vacía propia (el `osv-scanner.toml` del
  repositorio se ignora) y un entorno mínimo.
- Los errores, los timeouts y las salidas inesperadas se informan como `error` o `skipped`, nunca como «sin
  vulnerabilidades».

`osv-scanner` (>= 2.7.1) es opcional: sin él, `deps.vulnerable` queda `skipped` con una pista de instalación.

## Cómo leer `deps.outdated`

`update_type` (y por tanto la severidad: `major` = `low`, el resto = `info`) se calcula comparando los componentes
numéricos de la versión instalada y la última, así que es solo una pista:

- Los paquetes **CalVer** (`2024.1.1` -> `2025.1.0`) siempre parecen una actualización `major`.
- Los paquetes **0.x** no siguen ninguna convención fija: `0.5.2` -> `0.6.0` se informa como `minor` aunque pueda
  romper.
- Las prereleases van antes que la release y las `post` después; las colas numéricas largas (`2024.1.1.1`) se
  comparan enteras. La época de PEP 440 (`1!2.0`) manda sobre el resto del número.

Lo que no se evalúa nunca se descarta en silencio: `checks_run[].reason` lista los workspaces de npm (solo se revisa
el paquete raíz), las dependencias con especificadores que no son del registro (git, file, link, workspace, URL), las
dependencias sin versión en `package-lock.json` y las entradas de `npm outdated` cuyo `latest` o `wanted` no es una
versión. Las `devDependencies` sí se revisan.

## Modelo de seguridad

proy está pensado para poder apuntarlo a repositorios que no has escrito tú:

- **Cero escrituras.** Nunca modifica tus repositorios, nunca instala ni sincroniza dependencias y nunca ejecuta una
  corrección sugerida. Git se invoca con una configuración endurecida (hooks, `fsmonitor` y otros programas
  lanzados por configuración desactivados, sin bloqueos opcionales ni preguntas interactivas).
- **Lista blanca de órdenes.** Todo proceso externo (`git`, `gh`, `npm`, `uv`, `osv-scanner`) pasa por un único
  runner que valida el subcomando y los flags exactos contra una lista blanca antes de ejecutar, con un entorno
  mínimo, un timeout y límites de salida. Solo ese paquete puede lanzar procesos (lo exige el linter).
- **Nada del repositorio se ejecuta.** Los scripts, hooks, `.npmrc` y `osv-scanner.toml` del repositorio escaneado
  nunca se ejecutan ni se leen. La única excepción deliberada es el intérprete del `.venv` de un repositorio para
  `deps.outdated`, que solo corre en los repositorios que figuran en `trusted_repos` (o con `--trust-repos`).
- **El texto no confiable es inerte.** Todo lo que viene de terceros (títulos de PRs, nombres de ramas) se sanea y
  se hace seguro para terminal antes de imprimirlo. Los tokens con formatos conocidos se ocultan: cabeceras `Authorization` y credenciales `Bearer`, tokens de GitHub (`github_pat_...`, `ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`), de GitLab (`glpat-`) y de npm (`npm_`), y las credenciales incrustadas en URLs.
- **Sin telemetría propia.** Todo el tráfico de red es el de las herramientas externas listadas en [Privacidad](#privacidad), y `--offline` lo desactiva.

Para informar de una vulnerabilidad, mira [SECURITY.md](SECURITY.md).

## Hoja de ruta

- [x] **Fase 1 (v0.1.0):** CLI con `status` y `doctor`, JSON versionado (esquema v1).
- [ ] **Fase 1.1:** binarios de release para Linux, macOS y Windows con checksums (GoReleaser), tap de Homebrew, SBOM
  y atestación de procedencia, GIF regenerado en la CI, Windows en la matriz de CI, adaptadores de `deps.outdated`
  para Maven, Gradle y Flutter/pub y para Rust (`cargo outdated`), `proy init`, `proy config show`,
  `--absolute-paths` y colores opcionales (respetando `NO_COLOR`).
- [ ] **Fase 2:** `proy serve`, un panel web local de solo lectura en `127.0.0.1` que consume el mismo JSON.
- Fuera de alcance: gestionar tareas tipo Jira y escribir en tus repositorios.

## Contribuir

Issues y PRs bienvenidos. Antes de abrir un PR, lee [CONTRIBUTING.md](CONTRIBUTING.md).

## Licencia

MIT. Ver [LICENSE](LICENSE).
