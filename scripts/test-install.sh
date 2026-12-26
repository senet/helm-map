#!/usr/bin/env bash
# Installs the plugin with the real `helm`, against a release built from this
# checkout. A stand-in `curl` serves the release files, so nothing is published
# or downloaded from GitHub. Requires go and helm.
set -euo pipefail

cd "$(dirname "$0")/.."
WORK="$(mktemp -d)"
RELEASE="$WORK/release"
mkdir -p "$RELEASE" "$WORK/bin" "$WORK/build" "$WORK/plugin/scripts" "$WORK/data"

GOOS="$(go env GOOS)"
EXE="$(go env GOEXE)"
VERSION="$(sed -n 's/^PLUGIN_VERSION="\(.*\)"$/\1/p' scripts/install.sh)"
ARCHIVE="helm-map_${GOOS}_$(go env GOARCH).tar.gz"

go build -ldflags "-X main.version=${VERSION}" -o "$WORK/build/helm-map${EXE}" ./cmd/helm-map/
tar -czf "$RELEASE/$ARCHIVE" -C "$WORK/build" "helm-map${EXE}"
if command -v sha256sum >/dev/null 2>&1; then
  HASH="$(sha256sum "$RELEASE/$ARCHIVE" | awk '{print $1}')"
else
  HASH="$(shasum -a 256 "$RELEASE/$ARCHIVE" | awk '{print $1}')"
fi
echo "$HASH  $ARCHIVE" > "$RELEASE/checksums.txt"

cat > "$WORK/bin/curl" <<STUB
#!/usr/bin/env bash
while [ \$# -gt 0 ]; do
  case "\$1" in
    -o) out="\$2"; shift ;;
    -w) status=1; shift ;;
    https://github.com/senet/helm-map/releases/download/v${VERSION}/*) file="\${1##*/}" ;;
  esac
  shift
done
code=404
if [ -f "$RELEASE/\$file" ]; then
  cp "$RELEASE/\$file" "\$out"
  code=200
fi
[ -z "\${status:-}" ] || printf '%s' "\$code"
STUB
chmod +x "$WORK/bin/curl"

# No Go source here, so a failed download can't be hidden by a source build.
cp plugin.yaml "$WORK/plugin/"
cp scripts/install.sh "$WORK/plugin/scripts/"

export PATH="$WORK/bin:$PATH"
if command -v cygpath >/dev/null 2>&1; then
  HELM_DATA_HOME="$(cygpath -w "$WORK/data")"
  PLUGIN_SOURCE="$(cygpath -w "$WORK/plugin")"
else
  HELM_DATA_HOME="$WORK/data"
  PLUGIN_SOURCE="$WORK/plugin"
fi
export HELM_DATA_HOME
unset HELM_PLUGINS

helm version --short
helm plugin install "$PLUGIN_SOURCE"
OUTPUT="$(helm map version)"
echo "$OUTPUT"
[[ "$OUTPUT" == "helm-map ${VERSION} "* ]]
helm map chart testdata/multi-level-chart --dry-run
echo "Plugin install works on ${GOOS}."
