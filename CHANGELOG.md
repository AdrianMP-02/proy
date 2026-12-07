# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). The JSON schema is versioned separately (`schema_version`).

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
