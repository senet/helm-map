#!/usr/bin/env bash
set -euo pipefail

PLUGIN_VERSION="0.1.5"
PROJECT_NAME="helm-map"
GITHUB_REPO="senet/helm-map"

# Detect OS.
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  darwin|linux) ;;
  mingw*|msys*|cygwin*) OS="windows" ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

# Detect architecture.
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64)  ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

DOWNLOAD_URL="https://github.com/${GITHUB_REPO}/releases/download/v${PLUGIN_VERSION}/${PROJECT_NAME}_${OS}_${ARCH}.tar.gz"
CHECKSUM_URL="https://github.com/${GITHUB_REPO}/releases/download/v${PLUGIN_VERSION}/checksums.txt"

# Windows binaries need .exe, and Helm passes a Windows path there.
EXE=""
if [ "$OS" = "windows" ]; then
  EXE=".exe"
  if command -v cygpath >/dev/null 2>&1; then
    HELM_PLUGIN_DIR="$(cygpath -u "$HELM_PLUGIN_DIR")"
  fi
fi

echo "Installing helm-map v${PLUGIN_VERSION} for ${OS}/${ARCH}..."

install_from_release() {
  TMPDIR="$(mktemp -d)"
  trap 'rm -rf "$TMPDIR"' EXIT

  ARCHIVE_NAME="${PROJECT_NAME}_${OS}_${ARCH}.tar.gz"

  echo "Downloading pre-built binary..."
  HTTP_CODE="$(curl -sSL -w '%{http_code}' -o "${TMPDIR}/${ARCHIVE_NAME}" "$DOWNLOAD_URL")"
  if [ "$HTTP_CODE" != "200" ]; then
    echo "Download failed (HTTP ${HTTP_CODE})." >&2
    return 1
  fi

  # A checksum is an installation requirement.  Do not execute an archive when
  # the manifest is missing, malformed, or cannot be checked locally.
  if ! curl -fsSL -o "${TMPDIR}/checksums.txt" "$CHECKSUM_URL"; then
    echo "Failed to download release checksums." >&2
    return 1
  fi
  EXPECTED_HASH="$(awk -v file="$ARCHIVE_NAME" '$2 == file { count++; hash = $1 } END { if (count == 1) print hash; else exit 1 }' "${TMPDIR}/checksums.txt")" || {
    echo "Expected exactly one checksum entry for ${ARCHIVE_NAME}." >&2
    return 1
  }
  if ! [[ "$EXPECTED_HASH" =~ ^[[:xdigit:]]{64}$ ]]; then
    echo "Invalid SHA-256 checksum for ${ARCHIVE_NAME}." >&2
    return 1
  fi

  if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL_HASH="$(sha256sum "${TMPDIR}/${ARCHIVE_NAME}" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    ACTUAL_HASH="$(shasum -a 256 "${TMPDIR}/${ARCHIVE_NAME}" | awk '{print $1}')"
  else
    echo "A SHA-256 utility (sha256sum or shasum) is required." >&2
    return 1
  fi
  if [ "$EXPECTED_HASH" != "$ACTUAL_HASH" ]; then
    echo "Checksum verification failed!" >&2
    echo "  Expected: $EXPECTED_HASH" >&2
    echo "  Actual:   $ACTUAL_HASH" >&2
    return 1
  fi
  echo "Checksum verified."

  # Extract and install.
  mkdir -p "${HELM_PLUGIN_DIR}/bin"
  tar -xzf "${TMPDIR}/${ARCHIVE_NAME}" -C "${HELM_PLUGIN_DIR}/bin"
  chmod +x "${HELM_PLUGIN_DIR}/bin/${PROJECT_NAME}${EXE}"
}

build_from_source() {
  echo "Building from source..."
  if ! command -v go >/dev/null 2>&1; then
    echo "Error: Go is required to build from source. Install Go >= 1.22 and retry." >&2
    exit 1
  fi
  mkdir -p "${HELM_PLUGIN_DIR}/bin"
  cd "${HELM_PLUGIN_DIR}"
  go build -o "${HELM_PLUGIN_DIR}/bin/${PROJECT_NAME}${EXE}" \
    -ldflags "-X main.version=${PLUGIN_VERSION}" \
    ./cmd/helm-map/
  echo "Built from source successfully."
}

if ! install_from_release; then
  echo "Pre-built binary not available, falling back to source build..."
  build_from_source
fi

echo "helm-map v${PLUGIN_VERSION} installed successfully."
