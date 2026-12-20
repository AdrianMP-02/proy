# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). The JSON schema is versioned separately (`schema_version`).

## [Unreleased]

Planned as 0.2.0. The JSON schema goes from `1.0` to `1.1` (first MINOR since the freeze; additive only).

### Added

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
