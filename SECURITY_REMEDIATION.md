# Security and reliability remediation

Audit date: 2026-12-05

This document records the issues identified in the initial repository audit,
their expected impact, and the intended remediation. It is deliberately kept
with the source so the security work remains reviewable across sessions.

## Critical: unpinned release builder

The release workflow invokes GoReleaser with `version: latest` while the job
has a release-write GitHub token and imports the GPG release-signing key. A
compromised or unexpected upstream GoReleaser release could publish or sign
malicious release assets.

Remediation: pin GoReleaser to a reviewed, immutable release version and
upgrade it intentionally.

## High: installer accepts unverified archives

The installer proceeds if `checksums.txt` cannot be downloaded, does not
contain the selected archive, or no local SHA-256 utility is available. This
allows an unverified downloaded archive to be extracted and made executable.

Remediation: require one valid checksum entry and a local SHA-256 utility;
abort before extraction for every verification failure. A future enhancement
should also verify a detached release signature using a trusted public key.

## High: cyclic local chart dependencies can exhaust resources

With the default unlimited depth, a `file://` dependency cycle recursively
calls the resolver indefinitely. A malicious or malformed local chart can
therefore exhaust CPU/stack space.

Remediation: canonicalize chart paths, track the active dependency ancestry,
and return a cycle error. Preserve a separate user-configured depth limit.

## Medium: remote child-chart temporary directories leak

Each remote child resolution creates a new temporary directory and returns its
path without a corresponding cleanup. Repeated scans can fill temporary
storage.

Remediation: return cleanup ownership with a resolved remote child path and
remove the directory immediately after recursive parsing completes.

## Medium: terminal control-sequence injection

Chart metadata is printed directly to a TTY. Chart names, versions,
conditions, tags, and later resource metadata can contain ANSI/OSC control
characters that alter terminal output, titles, or clipboard state.

Remediation: render control characters as visible escaped text before writing
terminal output. Structured JSON remains encoded by `encoding/json`; DOT
already quotes its fields.

## Medium: dependency aliases are lost

Helm aliases are parsed but ignored. Valid unpacked charts under
`charts/<alias>` are missed, and the graph displays the source chart name in
place of the dependency instance.

Remediation: retain aliases in resolved dependencies, use aliases to locate
unpacked charts, and display the instance alias in the graph.

## Medium: graph node identity conflates distinct charts

Chart nodes are identified only by name and version. Distinct repositories or
separate aliases with the same source name/version collapse into one node and
retain arbitrary first-seen metadata, producing an inaccurate map.

Remediation: include repository and alias identity in dependency node IDs while
retaining the compact historical ID for unaliased dependencies without a
repository.

## Low: ambiguous reference and CLI/config handling

- Remote chart parsing splits every colon, which mishandles OCI references and
  registries with ports.
- `--dry-run` was accepted but did not alter resolver behavior.
- Unsupported chart output formats silently fell back to terminal output.
- Documented underscore-separated environment variables did not reliably map
  to camel-cased configuration keys.

Remediation: add reference parsing tests and a delimiter-aware parser; make
dry-run prevent remote child pulls; reject unsupported formats; explicitly bind
documented environment variable names.

## Verification expectations

Every remediation must include focused regression tests, followed by:

```bash
go test -race ./...
go vet ./...
```

The first audit run passed both checks using a writable temporary Go build
cache. The production implementation remains in progress; see the session
progress note under `.claude/helm-map-security-remediation.md`.
