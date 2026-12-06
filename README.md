# proy

CLI para vigilar el estado de tus repositorios. En desarrollo.

## Privacy

`proy doctor` never writes to your repositories and never installs or syncs anything (no `npm install`, `uv sync`,
`pip install`...). The dependency checks may send data to third parties:

| Check | What leaves your machine | To whom |
|---|---|---|
| `deps.vulnerable` (online) | ecosystem, name and version of the dependencies listed in your lockfiles | `api.osv.dev`, through the external `osv-scanner` binary |
| `deps.vulnerable` (repo visibility) | the `owner/repo` of the repository | `api.github.com`, through `gh` |
| `deps.outdated` (npm) | package names from `package.json` | `registry.npmjs.org`, through `npm` |
| `deps.outdated` (Python) | package names installed in the repository's `.venv` | `pypi.org`, through `uv` |

How it is limited:

- **Private repositories are opt-in.** With `[deps] osv = "auto"` (the default) or `"online"`, `osv-scanner` queries
  `api.osv.dev` only for public repositories or repositories without any remote. If the repository is private, or its
  visibility cannot be determined, `deps.vulnerable` is `skipped` until you list it in `[deps] osv_allow_private`.
  `"online"` behaves like `"auto"` in this version: it never bypasses `osv_allow_private`.
- `--offline` disables every check that uses the network (`gh.*` and `deps.*`).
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
  in full.

What is not evaluated is never dropped silently: `checks_run[].reason` lists npm workspaces (only the root package is
checked), dependencies with non-registry specifiers (git, file, link, workspace, URL) and dependencies without a version
in `package-lock.json`. `devDependencies` are checked.
