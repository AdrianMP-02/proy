# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). The JSON schema is versioned separately (`schema_version`).

## [Unreleased]

Planned as 0.2.0. The JSON schema goes from `1.0` to `1.1` (first MINOR since the freeze; additive only).

### Added

- `proy init`: prints a commented `config.toml` template (embedded in the binary) to stdout. It writes nothing
  (no file, no process, no network) and takes no arguments nor `--json`, `--config`, `--root`, `--repo`, `--offline`
  or `--trust-repos` (exit code 2). There is no `--write` in 0.2.
- `proy config show` (and `--json`): the effective value of every setting and its origin (`default`, `file`, `env`,
  `flag`), plus the `[[doctor.exclusions]]` rules with their state. Read-only: no process, no network, no writes, and
  credentials never appear. `doctor.fail_on` never shows the origin `flag` (`--fail-on` belongs to a `doctor` run).
  The resolved repositories are not listed yet.
- JSON schema `config` (`schema/v1/config.schema.json`, `kind: "config"`): a new document, additive (it does not change
  `status` or `doctor`; the 1.0 freeze test now walks an explicit `frozen10` list).
- `proy status` and `proy doctor` add the line `hint: run "proy init" to print a starter config` (stderr) to the
  "no configuration found" warning.
- `[[doctor.exclusions]]` in the configuration: silence specific `proy doctor` findings by `check`, `repo`,
  `subject`, with a mandatory `reason` and an optional (sometimes mandatory) `until` date. Excluded findings do not
  count for `--fail-on`, but they never disappear: `excluded[]` in the JSON, the `EXCLUDED` table and stderr warnings.
  `deps.vulnerable` rules require `repo`, `until` (at most 366 days) and a `subject` with the package and the advisory
  id spelled out; `gh.auth.broad_scopes` rules require `until`. A runtime control keeps any `high`/`critical` finding
  that a non-strict rule matches. See ADR-0005 and the README.
- A structural test (`doctor.MaxSeverity`) ties each check to its highest severity, to `KnownChecks` and to the
  checks that require strict exclusion rules.
- `proy doctor --show-excluded` (env `PROY_SHOW_EXCLUDED`) and `--no-exclusions` (env `PROY_NO_EXCLUSIONS`).
- JSON schema `1.1`: `doctor` gains `excluded[]` (not in the root `required`, so a 1.0 document still validates). A
  test freezes the 1.0 schema and checks that every change stays additive.

### Security

- `deps.vulnerable` exclusion rules are stricter: `subject` must fix the package and the advisory id literally
  (no braces, brackets or backslashes in those tokens), and `repo` must be anchored: it needs a literal path
  component and does not accept braces or brackets (`{/**,/b,/**}` used to pass and matched every repository).
- `deps.vulnerable` exclusion `repo` also rejects `.`, `..` and empty components, and must keep a literal component after
  canonicalization (`/x/../**`, `x/../../**` and similar used to collapse to `/**` and matched every repository).
- `deps.vulnerable` exclusion `repo` must start with `/` or `~/` and its literal prefix, measured on the canonical glob
  (symlinks resolved), must have at least two directories: `/home/u`, `/home/u/**` and `~/Proyectos/api` are accepted;
  `/home/**`, `/home/*/x`, `/**/proy`, `proy/**`, `./api` and `~/link/**` with `link` pointing to `/` are rejected
  (exit code 2). It is not required to lie under `[scan] roots`. This may invalidate a configuration that loaded before;
  exclusions only exist since v0.1.0, so no one is affected.

### Fixed

- `deps.outdated` no longer reports a false `info` finding with `update_type: "unknown"` for npm dependencies whose
  version is `git` or `linked`: a version that cannot be parsed is skipped with a note and never produces a finding.
- `updateType` contract change: a version that cannot be parsed now yields no finding (`unknown`, not newer) in Python
  as well as npm. Python entries with such a version are skipped with the same note as npm (`NoteBadVersion`) instead
  of being dropped silently or reported as `unknown`.
- A glob path with a trailing slash (`/a/b/`) no longer canonicalizes to `/a/b/b` when the last component does not exist.

### Changed

- `schema_version` is now `1.1`. The schemas are closed (`additionalProperties: false`): a 1.1 document does not
  validate against a local copy of the 1.0 schema; validate with the schema of the version `schema_version` says.
- The format of a check's `subject` is now part of the contract (exclusion globs match it): changing it is a
  breaking change for those who use exclusions.
- In CI do not load `--config` from an untrusted repository (the repository would choose which of its own
  vulnerabilities are hidden); use `--no-exclusions` on third-party pull requests.
- The `gh_error` message for a GitHub "not found" (HTTP 404 / "Could not resolve to a Repository") now names both
  possible causes (the repository does not exist or was renamed, or the `gh` login lacks access) and the next steps
  (`git remote -v`, `gh auth status`), with `owner/repo` taken from the parsed remote (never credentials or host).
  GitHub returns the same 404 for both causes, so no new error code is added: `errors[].code` stays `gh_error`,
  `github.status` stays `error` and the exit code stays 3. Only the human text changes.
- A `gh` failure caused by SAML/SSO enforcement now gives `gh_error` with "GitHub denied access to <owner>/<repo>:
  the organisation requires SSO authorisation for this token (check "gh auth status")" instead of the generic
  `gh failed (exit N)`. It is recognised from the phrases `SAML enforcement`, `single sign-on` or `SAML SSO` (this
  covers the GraphQL errors of `gh pr list`, which carry no `HTTP 403`), or from an `HTTP 403` together with `saml`
  or `sso` as an isolated word (not part of `sso-service`, `repos/o/sso-app`, `assorted`...). The stderr is never
  copied; rate limits are still classified first, SAML wins over "not found", and a generic 403 is unchanged.
  The `gh auth` scopes check, which has no repository, uses a neutral text without "this repository" or `git remote -v`.

## [0.1.0] - 2026-12-07

First release (phase 1). The JSON schema v1 (`schema/v1/`) is frozen with this version.

### Added

- `proy status`: git state (branch, upstream, ahead/behind, dirty counters, stash, last commit) and open pull
  requests of every repository, with stack detection.
- `proy doctor` with the checks `git.branch.orphan`, `git.branch.merged_pr_alive`, `deps.outdated` (npm and Python),
  `deps.vulnerable` (through `osv-scanner`) and `gh.auth.broad_scopes`.
- Stable JSON output (`--json`, schema `1.0`) and published JSON Schemas for both commands.
- Exit codes `0` to `4` and `130`; `doctor --fail-on <severity>`.
- TOML configuration (`config.toml`, `PROY_*` variables and flags), `--offline` and `--trust-repos`.
- Security model: no writes, allowlist of external commands, nothing from the scanned repository is executed
  (see the README), and a Privacy section listing the data that can leave the machine.
- Bilingual README (English and Spanish), MIT license, security policy and a demo recording script
  (`docs/demo.tape`).

### Fixed

- `deps.vulnerable`: the copies of lockfiles handed to `osv-scanner` are now capped at 32 MiB in total, not only
  per file.
- `deps.outdated` (npm): entries whose `latest` or `wanted` is not a version now add a fixed note instead of being
  dropped silently; an empty `{"error":{}}` object with exit code 1 is a failure, not "up to date".
- Version comparison understands PEP 440 epochs (`1!2.0`).

[0.1.0]: https://github.com/AdrianMP-02/proy/releases/tag/v0.1.0
