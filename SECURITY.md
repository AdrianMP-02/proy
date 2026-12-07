# Security policy

## Reporting a vulnerability

Please **do not open a public issue** for a security problem. Use GitHub's private vulnerability reporting instead:

1. Go to the [Security tab](https://github.com/AdrianMP-02/proy/security) of the repository.
2. Choose **Report a vulnerability** (direct link:
   <https://github.com/AdrianMP-02/proy/security/advisories/new>).
3. Describe the problem, the affected version (`proy --version`) and, if you can, a minimal way to reproduce it.

You will get an acknowledgement as soon as possible, and I will keep you informed until it is fixed. Once there is a
fix, the advisory is published and you are credited if you wish.

## Supported versions

Only the latest release receives security fixes.

## Scope

proy is a read-only tool: it must never write to the repositories it inspects, run code from them (apart from the
documented, opt-in `trusted_repos` case) or make network requests other than the ones listed in the *Privacy* section of the
[README](README.md). Anything that breaks one of those guarantees is a vulnerability, for example:

- a way to make proy write to, or execute something inside, a scanned repository;
- a command or flag that escapes the allowlist of external commands;
- untrusted text (branch names, pull request titles) that reaches the terminal unsanitised;
- a secret that ends up in the output.
