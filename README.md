# helm-map

[![CI](https://github.com/senet/helm-map/actions/workflows/ci.yml/badge.svg)](https://github.com/senet/helm-map/actions/workflows/ci.yml)
[![Release](https://github.com/senet/helm-map/actions/workflows/release.yml/badge.svg)](https://github.com/senet/helm-map/actions/workflows/release.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/senet/helm-map)](go.mod)
[![Coverage](https://codecov.io/gh/senet/helm-map/branch/main/graph/badge.svg)](https://codecov.io/gh/senet/helm-map)
[![License](https://img.shields.io/github/license/senet/helm-map)](LICENSE)

A Helm plugin that visualises chart dependency trees and release resource maps.

## Architecture

![helm-map plugin architecture](helm_map_plugin_architecture.svg)

See [ARCHITECTURE.md](ARCHITECTURE.md) for full design details.

## Features

- **Chart dependency graph** — recursively resolve and display chart dependencies from `Chart.yaml` / `Chart.lock`
- **Multiple output formats** — terminal tree (ANSI coloured), JSON (machine-readable), DOT (Graphviz-compatible), SVG (natively rendered — no system Graphviz required)
- **Conditional dependencies** — shows `condition` and `tags` annotations on optional deps
- **Lock file support** — uses pinned versions from `Chart.lock` when available
- **Legacy support** — reads `requirements.yaml` for Helm v2 charts

## Installation

### Helm v3

```bash
helm plugin install https://github.com/senet/helm-map
```

### Helm v4 (signature-verified)

Helm v4 verifies plugin signatures by default. Download the signing key and
install from the release tarball:

```bash
curl -sL https://github.com/senet/helm-map/raw/main/helm-map.gpg -o /tmp/helm-map.gpg
helm plugin install --keyring /tmp/helm-map.gpg \
  https://github.com/senet/helm-map/releases/latest/download/helm-map.tgz
```

Or import the key into your GPG keyring for automatic verification:

```bash
curl -sL https://github.com/senet/helm-map/raw/main/helm-map.pub | gpg --import
gpg --export > ~/.gnupg/pubring.gpg
helm plugin install https://github.com/senet/helm-map/releases/latest/download/helm-map.tgz
```

Pre-built binaries are downloaded automatically for Linux and macOS (amd64/arm64), and Windows (amd64).
On Windows, run the install command from Git Bash, because the install script needs `bash`.
SHA-256 checksums are verified on every install. If no binary is available for your platform,
the installer falls back to building from source (requires Go 1.22+).

### Build from source

```bash
git clone https://github.com/senet/helm-map.git
cd helm-map
make build
make install-local
```

## Compatibility

| Helm Version | Status | Notes |
|---|---|---|
| v3.18+ | Tested | Full support (VCS install) |
| v4.1+ | Tested | Full support (signed tarball install) |

## Usage

### Chart dependency tree

```bash
# Local chart
helm map chart ./my-chart

# With depth limit
helm map chart ./my-chart --depth 2

# JSON output
helm map chart ./my-chart --output json
```

### DOT output (Graphviz)

```bash
# Emit Graphviz DOT to stdout
helm map chart ./my-chart --output dot

# Pipe directly through Graphviz for PNG/PDF/etc.
helm map chart ./my-chart --output dot | dot -Tpng -o graph.png
helm map chart ./my-chart --output dot | dot -Tpdf -o graph.pdf
```

### SVG output (self-contained)

```bash
# Produce a standalone SVG — no system Graphviz required
helm map chart ./my-chart --output svg > graph.svg

# Open in browser
helm map chart ./my-chart --output svg > graph.svg && xdg-open graph.svg
```

SVG rendering uses a bundled Graphviz WASM engine ([go-graphviz](https://github.com/goccy/go-graphviz)), so the binary is fully self-contained across Linux, macOS, and Windows.

### Flat dependency list

```bash
helm map deps ./my-chart
helm map deps ./my-chart --output json
```

### Version

```bash
helm map version
```

## Example Output

```
my-app (Chart 1.0.0)
├── backend (Chart 2.0.0)
│   └── postgresql (Chart 12.0.0)  [postgresql.enabled]
├── frontend (Chart 1.5.0)
└── redis (Chart 17.3.7)  [redis.enabled] [tags: cache]
```

## How Subcharts Are Found

For each dependency, helm-map looks for the chart in this order:

1. The directory in a `file://` repository
2. An unpacked chart in `charts/`
3. A packaged chart (`.tgz`) in `charts/`, as saved by `helm dependency build`. With a `Chart.lock`, it must be the locked version
4. The remote repository, unless you pass `--dry-run`

If a chart can't be loaded, helm-map still lists it and prints a warning to stderr, because its own dependencies are missing from the output.

## Commands

| Command | Description | Status |
|---------|-------------|--------|
| `chart` | Dependency graph of a chart | ✅ Available |
| `deps` | Flat dependency list | ✅ Available |
| `release` | Resource map of a live release | 🔜 Phase 2 |
| `live` | Map of all releases in a namespace | 🔜 Phase 2 |
| `push` | Push graph to helm-map.com API | 🔜 Phase 2 |
| `version` | Print plugin version | ✅ Available |

## Global Flags

| Flag | Description | Default |
|------|-------------|---------|
| `--output, -o` | Output format: terminal, json, dot, svg | terminal |
| `--depth` | Max dependency depth (0 = unlimited) | 0 |
| `--with-images` | Include container images in graph | false |
| `--dry-run` | Resolve deps from local files only, without pulling charts | false |
| `--namespace, -n` | Override namespace | from `HELM_NAMESPACE` |
| `--kubeconfig` | Override kubeconfig path | |
| `--kube-context` | Override Kubernetes context | |

## Configuration

helm-map reads configuration from (highest priority first):

1. CLI flags
2. Environment variables (`HELM_MAP_OUTPUT`, `HELM_MAP_DEPTH`, etc.)
3. Config file: `$HELM_DATA_HOME/helm-map/config.yaml`
4. Built-in defaults

## Development

```bash
# Build
make build

# Run tests
make test

# Lint
make lint

# Coverage report
make cover
```

## Release Signing

All release archives are signed with GPG. Each `.tar.gz` has a corresponding `.prov` signature file and SHA-256 checksums are verified automatically by the install script.

A signed plugin tarball (`helm-map.tgz` + `helm-map.tgz.prov`) is published with every release for Helm v4 signature verification. The binary keyring file (`helm-map.gpg`) can be used directly with `--keyring`.

To verify a release manually:

```bash
gpg --import helm-map.pub
gpg --verify helm-map_linux_amd64.tar.gz.prov helm-map_linux_amd64.tar.gz
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup and guidelines.

## Security

To report a vulnerability, see [SECURITY.md](.github/SECURITY.md).

## License

Apache License 2.0 — see [LICENSE](LICENSE) for details.
