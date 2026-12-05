# Security remediation progress

## 2026-12-05

Requested a full remediation pass following the repository bug and security audit.

Planned work:

- Pin the release builder and make binary checksum verification fail closed.
- Prevent cyclic dependency recursion and clean up remote dependency directories.
- Preserve Helm dependency aliases and make graph identities repository/alias aware.
- Sanitize terminal-bound chart metadata and reject invalid output choices.
- Make `--dry-run` prevent remote dependency pulls and support documented environment names.

Status: implementation in progress. The top-level `SECURITY_REMEDIATION.md`
contains the durable, reviewable issue register and remediation plan.

Checkpoint: the issue register was committed and pushed as `4fb68d1` before
implementation continued. The current working tree contains the remediation
and regression tests. On the current rebased tree, `go test -race ./...` and
`go vet ./...` passed using temporary writable Go caches.

Implemented in the pending commit:

- Fail-closed release checksum verification and a pinned GoReleaser binary.
- Cycle detection, remote-child temporary-directory cleanup, alias-aware
  traversal, and safer remote reference splitting.
- Repository/alias-aware graph IDs, terminal control-character escaping,
  explicit format validation, documented configuration environment bindings,
  and dry-run remote-child pull suppression.
