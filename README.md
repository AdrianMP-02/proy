# proy

> What's going on across your repos, in one command.

[English](README.md) · [Español](README.es.md)

[![CI](https://github.com/AdrianMP-02/proy/actions/workflows/ci.yml/badge.svg)](https://github.com/AdrianMP-02/proy/actions)
![License](https://img.shields.io/badge/license-MIT-blue)
![Status](https://img.shields.io/badge/status-phase%201-orange)

<!-- Demo GIF: recorded with vhs from docs/demo.tape (see docs/record-demo.sh). -->
![proy demo](docs/demo.gif)

*The demo runs on throwaway repositories created by `docs/demo-setup.sh`, with stand-ins for `gh` and `osv-scanner`
so that it needs no network and no account.*

## The problem

With 5, 10 or 20 repositories open, knowing "what is pending" means entering each one: `git status`,
`git branch -vv`, `gh pr list`, `npm outdated`... Orphan branches pile up, local branches of already merged pull
requests stay alive and vulnerable dependencies go unnoticed. **proy** summarises all of it in one command and
returns it as stable, versioned JSON.

## Installation

```sh
go install github.com/AdrianMP-02/proy/cmd/proy@latest
```

`go install` puts the binary in `$(go env GOBIN)`, or `$(go env GOPATH)/bin` (usually `~/go/bin`) when `GOBIN` is
unset. If your shell reports `proy: command not found`, add that directory to your `PATH`:

```sh
fish_add_path ~/go/bin                                   # fish
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.bashrc     # bash (use ~/.zshrc for zsh)
```

Requirements:

- **Go** (the version in `go.mod`) to install it.
- **git >= 2.44** (required; proy checks it at startup).
- [`gh`](https://cli.github.com), authenticated, **optional**: without it, pull request data and the checks that need
  it are reported as unavailable or `skipped`, never as "all good". The minimum accepted without a warning is `repo` / `read:org` (plus read-only scopes); a read-only fine-grained token also works, but then `gh.auth.broad_scopes` is reported as `skipped` because its scopes cannot be verified.
- [`osv-scanner`](https://google.github.io/osv-scanner/installation/) **>= 2.7.1**, optional: enables
  `deps.vulnerable`. `npm` and `uv` are optional too (`deps.outdated`).

Linux and macOS are covered by CI. Windows is not tested yet (phase 1.1).

```sh
proy --version
```

## Usage

```sh
proy status                  # git state + open pull requests of every repo
proy doctor                  # orphan branches, merged PRs with a live branch, dependencies
proy status --json | jq .    # JSON with a versioned schema
proy doctor --fail-on high   # exit code 1 if there is a finding of severity >= high
proy init > config.toml      # print a commented starter configuration (writes nothing itself)
proy config show             # effective value of every setting and where it comes from
```

Which repositories are scanned: `--root <dir>` (repeatable), `--repo <dir>` (repeatable) or the config file below.
With no configuration at all, proy scans the **current directory** (depth 3) and says so on stderr.

Global flags: `--config <file>` (env `PROY_CONFIG`), `--root`, `--repo`, `--offline` (env `PROY_OFFLINE`),
`--trust-repos` (env `PROY_TRUST_REPOS`), `--json`. `doctor` adds `--fail-on none|info|low|medium|high|critical`
(env `PROY_FAIL_ON`), `--show-excluded` (env `PROY_SHOW_EXCLUDED`) and `--no-exclusions` (env `PROY_NO_EXCLUSIONS`),
see [Excluding findings](#excluding-findings). Precedence: flags > `PROY_*` variables > config file > defaults.

### What `doctor` detects

| Check | What it reports | Severity |
|---|---|---|
| `git.branch.orphan` | Local branch with no upstream (or a gone one), with no open or merged pull request, that is not the base of an open PR | `low` |
| `git.branch.merged_pr_alive` | A local branch whose PR was already merged and still exists locally (`medium` if it has commits after the merge) | `low` / `medium` |
| `deps.outdated` | Outdated npm (`package.json` + `package-lock.json`) and Python (`.venv`, via `uv`) dependencies; see [Reading `deps.outdated`](#reading-depsoutdated) | `info` (patch/minor), `low` (major) |
| `deps.vulnerable` | Known vulnerabilities in lockfiles, through `osv-scanner` | from the advisory (`medium` if it has none) |
| `gh.auth.broad_scopes` | The `gh` token has scopes beyond the minimal set (never prints the token) | `medium` |

Every check that cannot run says why in `checks_run` (`ran`, `skipped` or `error`). `fix_hint` is only text:
**proy never runs it.**

Example (demo repositories):

```text
$ proy doctor
SEVERITY  CHECK                       REPO   SUBJECT                                                 MESSAGE                                                              FIX
high      deps.vulnerable             ~/api  lodash@4.17.15 GHSA-35jh-r3h4-6jhm [package-lock.json]  lodash 4.17.15 is affected by GHSA-35jh-r3h4-6jhm                    -
low       git.branch.merged_pr_alive  ~/api  fix/typo                                                PR #12 was merged but local branch 'fix/typo' still exists           git branch -d -- 'fix/typo'
low       git.branch.orphan           ~/web  spike/old-router                                        Local branch 'spike/old-router' has no upstream and no pull request  -
```

### JSON output and schema v1

`--json` writes a single JSON document to stdout (human-readable warnings go to stderr). The envelope is the same
for both commands:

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

`kind` is `status` or `doctor` (`proy config show --json` is a separate document, `kind` `config`, described in
[Inspecting the configuration](#inspecting-the-configuration-proy-config-show)); `status` has `repos[]` with branch, upstream, ahead/behind, dirty counters, stash,
last commit, remote and `github` (state and open PRs) instead of `checks_run`, `summary` and `findings`.
`doctor` also has `excluded[]` (since 1.1): the findings removed by an exclusion rule, each with the rule that
excluded it (`rule`, `reason`, `until`). `summary` and `findings` only count what is **not** excluded.
The JSON Schemas are in [`schema/v1/`](schema/v1/) (`status.schema.json`, `doctor.schema.json`, `config.schema.json`),
generated from the Go types with `make schema`.

**Compatibility:** `schema_version` is `MAJOR.MINOR`. The v1 schema is frozen with release 0.1.0: from then on only
additive changes (MINOR) are made, and an incompatible change means a new `schema/v2/`. Some fields are open sets
(for example `github.status`): consumers must tolerate unknown values.

**Schema 1.1:** `excluded[]` is the first MINOR change (additive). A 1.0 document still validates against the 1.1
schema, but the schemas are closed (`additionalProperties: false`), so a 1.1 document does **not** validate against a
local copy of the 1.0 schema: validate with the schema of the version `schema_version` says. The new document
`config` (`config.schema.json`) is also additive: it comes only from the new `config show` subcommand and no existing
schema changes. Read `kind` before interpreting a document.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Everything processed; for `doctor`, no finding at or above `--fail-on` (default `none`) |
| `1` | `doctor`: at least one finding with severity >= `--fail-on` |
| `2` | Usage or configuration error (also: git missing or older than 2.44) |
| `3` | Partial: some repo or check ended in `error` (or PR data is missing), but the output is valid |
| `4` | Total failure: no repository could be processed |
| `130` | Interrupted (SIGINT, SIGTERM, SIGHUP) |

When several apply, the highest priority wins: `2` > `4` > `3` > `1` > `0`.

### Configuration

`config.toml` is read from `$XDG_CONFIG_HOME/proy/config.toml` (or `~/.config/proy/config.toml`), or from
`--config` / `PROY_CONFIG`. Unknown keys are an error (so nobody pastes a `token = ...` believing it is used: proy
never reads credentials from this file). Values below are the defaults unless marked otherwise.

#### Starter configuration: `proy init`

`proy init` prints a commented `config.toml` template to **stdout** and exits with 0. It never creates or modifies a
file, starts a process or uses the network: proy still writes nothing to disk. Save the output yourself, for example
`proy init > ~/.config/proy/config.toml` (create the directory first). The file is read from
`$XDG_CONFIG_HOME/proy/config.toml` when `XDG_CONFIG_HOME` is set to an absolute path and from
`~/.config/proy/config.toml` otherwise (on macOS too). `init` takes no arguments and rejects `--json`, `--config`,
`--root`, `--repo`, `--offline` and `--trust-repos` with exit code 2. When there is no configuration, `status` and
`doctor` end their warning with `hint: run "proy init" to print a starter config` (on stderr).

```toml
config_version = 1
offline = false

[scan]
roots = ["~/projects"]          # default: [] (then: the current directory)
max_depth = 3
follow_symlinks = false         # true is rejected in phase 1: symlinks are never followed
exclude = ["**/node_modules", "**/.venv", "**/vendor", "**/target", "**/.cache"]
repos = ["~/dotfiles"]          # single repositories outside the roots (default: [])
ignore = ["~/projects/archive/**"]  # default: []

[github]
enabled = true                  # false: gh is never invoked
host = "github.com"
# A PR whose head branch matches one of these globs cannot be the base of a stack.
long_lived_branches = ["main", "master", "develop", "dev", "staging", "release/*", "hotfix/*"]

[deps]
trusted_repos = []              # repos where the Python interpreter of .venv may run (see Privacy)
osv = "auto"                    # auto | online | offline | off
osv_allow_private = []          # private repos allowed to query api.osv.dev

[doctor]
checks = ["git.branch.orphan", "git.branch.merged_pr_alive", "deps.outdated", "deps.vulnerable", "gh.auth.broad_scopes"]
fail_on = "none"                # none | info | low | medium | high | critical
timeout_seconds = 60            # per external command

# Silence known findings (see "Excluding findings"); none by default.
# [[doctor.exclusions]]
# check  = "deps.outdated"
# repo   = "~/projects/admin"
# subject = "npm:typescript"
# reason = "TS7 postponed"
# until  = 2027-01-09
```

#### Inspecting the configuration: `proy config show`

`proy config show` prints the **effective** value of every setting and where it comes from, using the same
precedence as every command (flags > `PROY_*` variables > config file > defaults). It is read-only: it starts no
process, uses no network and writes nothing, so it also works without `git`. Credentials and any other environment
variable never appear in its output: only the `PROY_*` variables that proy recognises are looked at.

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

Origins are `default`, `file`, `env` (with the variable name) and `flag` (with the flag name). A key that is present in
the file has origin `file` even when it equals the default. Values are shown after normalisation (paths under your
home directory as `~/…`). The first line says which file was loaded (`default path`, `flag --config`,
`env PROY_CONFIG`) or `none`. Active and expired `[[doctor.exclusions]]` rules are listed after the settings.
`config show` accepts the global flags only: **`--fail-on` passed to `doctor` overrides `doctor.fail_on` for that run**
and `config show` cannot know it, so `doctor.fail_on` never shows the origin `flag`. `PROY_SHOW_EXCLUDED`,
`PROY_NO_EXCLUSIONS` and `PROY_NO_COMPACT` are presentation options of `doctor`, not settings, and are not listed. An
invalid configuration gives the same error and exit code 2 as `status` and `doctor`, with no partial output.

With `--json` the document has `kind` `config` and its own schema, `schema/v1/config.schema.json`:
`config_file` (`path`, `source`: `default_path`, `flag`, `env` or `none`), `settings[]` (`key`, `value`, `origin`,
`origin_detail`) and `exclusions[]`. `value` is a boolean, an integer, a string or an array of strings; `origin` is an
open set (documented values: `default`, `file`, `env`, `flag`) and `origin_detail` is the file path, the variable or
the flag (`null` for `default`). It has no `offline` field of the status/doctor envelope: the effective `offline` is one
more setting. The resolved repositories are not listed yet.

#### Excluding findings

`[[doctor.exclusions]]` silences **specific findings** of `proy doctor` (to silence a whole check use
`[doctor] checks`; to leave repos out, `[scan] ignore`). Excluded findings do not count for `--fail-on` (exit code
`1`) or for `summary`, but they **never disappear silently**: they are listed in `excluded[]` of the JSON, in the
`EXCLUDED` table (`--show-excluded` lists all of them; `high` and `critical` ones are always listed) and the count is
printed after the findings table. Rules only come from the config file (no variable or flag adds rules) and apply only
to `doctor`; `status` ignores them.

| Key | Required | Meaning |
|---|---|---|
| `check` | yes | Exact check id (no wildcards). |
| `repo` | no (yes for `deps.vulnerable`) | Path glob, same treatment as `trusted_repos`; compared with the canonical path of the repo. Not allowed for `gh.auth.*` (global checks). |
| `subject` | no (yes for `deps.vulnerable`) | Glob over the finding `subject`. **`/` is not a separator**: `*` and `**` match anything, including `/`. `?`, `[...]`, `{a,b}` and `\` escapes work. |
| `reason` | yes | Why (1-200 characters, no control characters). Shown in the output. |
| `until` | no (yes for `deps.vulnerable` and `gh.auth.broad_scopes`) | A TOML local date **without quotes** (`2027-01-09`): last day of validity, inclusive, compared in **UTC** (the rule expires when the UTC day ends). A string, a date-time or a time is an error. |

Subject formats: `deps.outdated` is `npm:<pkg>` or `pypi:<pkg>` (`npm:@types/*` matches every `@types/...` package);
`deps.vulnerable` is `<pkg>@<version> <advisory> [<lockfile>]`; `gh.auth.broad_scopes` is `scopes`. To match the
literal brackets of a lockfile, escape them: in TOML single quotes `'lodash@4.17.20 GHSA-35jh-r3h4-6jhm \[frontend/package-lock.json\]'`
(with double quotes the backslash is doubled: `"\\["`).

- **`deps.vulnerable`** (can be `high`/`critical`): `repo` and `until` (at most 366 days from today, UTC) are required,
  and `subject` must fix the **package and the advisory id literally**: `"lodash@* GHSA-35jh-r3h4-6jhm **"` or
  `"@types/node@* CVE-2024-12345 **"`. The version accepts only `*` and `?` (no `{ } [ ] \`), the lockfile accepts any
  glob; in these rules `*` does not cross spaces (use `**` for the lockfile). `repo` must contain at least one literal
  path component: `*`, `**`, `/**` or `**/*` are rejected (they would match every repository). In `deps.vulnerable`
  rules, `repo` does not accept braces or brackets (`{`, `}`, `[`): alternations such as `{/**,/b}` can match every path. `repo` must also be a clean path: no empty, `.` or `..` components (so no trailing slash or `//`), because they collapse when the path is canonicalized (`/x/../**` would become `/**`); and after canonicalization it must keep at least one literal component. Advisory prefixes accepted:
  `GHSA-`, `CVE-`, `PYSEC-`, `OSV-`, `GO-`, `RUSTSEC-`; any other prefix is a configuration error (exit code 2).
- **`gh.auth.broad_scopes`**: `until` is required and at most 366 days away, so the acceptance is reviewed at least once
  a year.
- **Runtime control:** a `high`/`critical` finding is only excluded by a rule with a strict `subject` and an `until`,
  whatever its `check`. Otherwise it stays in `findings`, counts for `--fail-on` and stderr says
  `warning: exclusion #K cannot exclude high/critical finding <id>: rule lacks subject/until`.
- An expired rule is not an error: its findings come back and stderr says so. `notice: exclusion #K (check) matched
  no finding` helps to clean up stale rules. `#K` is the position of the rule in the file, starting at 1 (the same
  number as `excluded[].exclusion.rule` and the `RULE` column).
- Every run with a `high`/`critical` exclusion prints `warning: N high/critical finding(s) excluded by configuration`
  on stderr. `--no-exclusions` ignores every rule for that run: use it to audit.

**In CI, do not load `--config` from an untrusted repository** (for example the checkout of an external pull request):
that lets the repository decide which of its own vulnerabilities are hidden. Take the configuration with exclusions
from a source you control (protected branch, pipeline secret or a separate configuration repository) and run with
`--no-exclusions` on third-party pull requests.

## Privacy

`proy` never writes to your repositories and never installs or syncs the dependencies of a repository (no
`npm install`, `uv sync`, `pip install`...). It has no telemetry of its own, but the external tools it drives (`gh`,
`osv-scanner`, `npm`, `uv`) use the network and may send data to third parties:

| Check | What leaves your machine | To whom |
|---|---|---|
| `deps.vulnerable` (online) | ecosystem, name and version of the dependencies listed in your lockfiles | `api.osv.dev`, through the external `osv-scanner` binary |
| `status` and `doctor` (pull requests) | the `owner/repo` of every repository with a GitHub remote (`gh pr list`; `doctor` also asks for merged PRs) | `api.github.com` (or your `[github] host`), through `gh` |
| `gh.auth.broad_scopes` | your `gh` credentials, to read the scopes of the token (`gh api user`) | `api.github.com`, through `gh` |
| `deps.vulnerable` (repo visibility) | the `owner/repo` of the repository (`gh repo view`) | `api.github.com`, through `gh` |
| `deps.vulnerable` (`osv = "offline"`) | nothing about your packages; it downloads the OSV vulnerability databases per ecosystem and caches them locally | OSV database storage, through `osv-scanner` |
| `deps.outdated` (npm) | package names from `package.json` | `registry.npmjs.org`, through `npm` |
| `deps.outdated` (Python) | package names installed in the repository's `.venv` | `pypi.org`, through `uv` |

How it is limited:

- **Private repositories are opt-in.** With `[deps] osv = "auto"` (the default) or `"online"`, `osv-scanner` queries
  `api.osv.dev` only for public repositories or repositories without any remote. If the repository is private, or its
  visibility cannot be determined, `deps.vulnerable` is `skipped` until you list it in `[deps] osv_allow_private`.
  `"online"` behaves like `"auto"` in this version: it never bypasses `osv_allow_private`.
- `--offline` disables every check and every query that uses the network: no `gh` call at all (so no PR data) and no `deps.*`.
- `[github] enabled = false` stops proy from ever invoking `gh`.
- `[deps] osv = "off"` disables `deps.vulnerable`; `osv = "offline"` uses the local `osv-scanner` databases (it downloads
  them per ecosystem, without sending package names).
- Python `deps.outdated` runs the interpreter of the repository's `.venv`, so it only runs in repositories you trust:
  `[deps] trusted_repos = ["~/projects/api"]` or `--trust-repos`.
- `npm outdated` runs on a temporary copy of `package.json` and `package-lock.json` (with its own temporary npm cache):
  the repository's `.npmrc` is never read, and only the public npm registry is contacted. `uv` also uses a temporary
  cache. Lockfiles are copied to a temporary directory before `osv-scanner` reads them.
- `osv-scanner` receives explicit lockfiles only (`-L`), an empty configuration of its own (the repository's
  `osv-scanner.toml` is ignored) and a minimal environment.
- Errors, timeouts and unexpected output are reported as `error` or `skipped`, never as "no vulnerabilities".

`osv-scanner` (>= 2.7.1) is optional: without it `deps.vulnerable` is `skipped` with an installation hint.

## Reading `deps.outdated`

`update_type` (and therefore the severity: `major` = `low`, the rest = `info`) is computed by comparing the numeric
components of the installed and the latest version, so it is only a hint:

- **CalVer** packages (`2024.1.1` -> `2025.1.0`) always look like a `major` update.
- **0.x** packages follow no fixed convention: `0.5.2` -> `0.6.0` is reported as `minor` although it may break.
- Pre-releases sort before the release and `post` releases after it; long numeric tails (`2024.1.1.1`) are compared
  in full. A PEP 440 epoch (`1!2.0`) outranks the rest of the number.

What is not evaluated is never dropped silently: `checks_run[].reason` lists npm workspaces (only the root package is
checked), dependencies with non-registry specifiers (git, file, link, workspace, URL) and dependencies without a version
in `package-lock.json`, and `npm outdated` entries whose `latest` or `wanted` is not a version. `devDependencies` are checked.

## Security model

proy is designed to be safe to point at repositories you did not write:

- **Zero writes.** It never modifies your repositories, never installs or syncs dependencies and never runs a
  suggested fix. Git is invoked with hardened settings (hooks, `fsmonitor` and other config-driven programs disabled,
  no optional locks, no prompts).
- **Command allowlist.** Every external process (`git`, `gh`, `npm`, `uv`, `osv-scanner`) goes through a single
  runner that validates the exact subcommand and flags against an allowlist before executing, with a minimal
  environment, a timeout and output limits. Only that package may spawn processes (enforced by the linter).
- **Nothing from the repo is executed.** Scripts, hooks, `.npmrc` and `osv-scanner.toml` of the scanned repository
  are never run or read. The one deliberate exception is the Python interpreter of a repository's `.venv` for
  `deps.outdated`, which only runs in repositories you list in `trusted_repos` (or with `--trust-repos`).
- **Untrusted text stays inert.** Everything that comes from third parties (PR titles, branch names) is sanitised
  and made terminal-safe before it is printed. Tokens in well-known formats are redacted: `Authorization` headers and `Bearer` credentials, GitHub tokens (`github_pat_...`, `ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`), GitLab (`glpat-`) and npm (`npm_`) tokens, and credentials embedded in URLs.
- **No telemetry of its own.** All network traffic comes from the external tools listed in [Privacy](#privacy), and `--offline` disables it.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Roadmap

- [x] **Phase 1 (v0.1.0):** CLI with `status` and `doctor`, versioned JSON (schema v1).
- [ ] **Phase 1.1:** release binaries for Linux, macOS and Windows with checksums (GoReleaser), Homebrew tap, SBOM
  and build provenance attestation, GIF regenerated in CI, Windows in the CI matrix, `deps.outdated` adapters for
  Maven, Gradle and Flutter/pub plus Rust (`cargo outdated`), `proy init`, `proy config show`, `--absolute-paths`
  and optional colours (honouring `NO_COLOR`).
- [ ] **Phase 2:** `proy serve`, a local read-only web panel bound to `127.0.0.1` that consumes the same JSON.
- Out of scope: Jira-style task management and writing to your repositories.

## Contributing

Issues and pull requests are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) first (currently in Spanish).

## License

MIT. See [LICENSE](LICENSE).
