package resolver_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/senet/helm-map/internal/engine/resolver"
)

// installFakeHelm puts a fake `helm` executable on PATH. The script is written
// by the caller; it receives the real helm arguments.
func installFakeHelm(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake helm shell script is not portable to windows")
	}
	binDir := t.TempDir()
	helmPath := filepath.Join(binDir, "helm")
	if err := os.WriteFile(helmPath, []byte("#!/usr/bin/env bash\nset -euo pipefail\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("writing fake helm: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

const fakeHelmPullScript = `
ref="${2:?missing ref}"
shift 2
untardir=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --untardir) untardir="$2"; shift 2 ;;
    --version|--repo) shift 2 ;;
    --untar) shift ;;
    *) shift ;;
  esac
done
name="${ref##*/}"
name="${name%%:*}"
mkdir -p "$untardir/$name"
cat > "$untardir/$name/Chart.yaml" <<EOF
apiVersion: v2
name: $name
version: 9.9.9
dependencies:
  - name: grandchild
    version: 4.5.6
EOF
`

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

func makeTar(t *testing.T, archive string, entries ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("tar-based test is not portable to windows")
	}
	base := filepath.Dir(entries[0])
	names := make([]string, len(entries))
	for i, entry := range entries {
		rel, err := filepath.Rel(base, entry)
		if err != nil {
			t.Fatalf("relativising %s: %v", entry, err)
		}
		names[i] = rel
	}
	args := append([]string{"-czf", archive, "-C", base}, names...)
	if out, err := exec.Command("tar", args...).CombinedOutput(); err != nil {
		t.Fatalf("creating tar archive: %v\n%s", err, out)
	}
}

func TestResolve_LocalArchive(t *testing.T) {
	parent := t.TempDir()
	writeChart(t, filepath.Join(parent, "archived"), "apiVersion: v2\nname: archived\nversion: 1.2.3\ndependencies:\n  - name: dep\n    version: 1.0.0\n")
	archive := filepath.Join(t.TempDir(), "archived-1.2.3.tgz")
	makeTar(t, archive, filepath.Join(parent, "archived"))

	deps, meta, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: archive})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Name != "archived" {
		t.Errorf("expected chart name 'archived', got %q", meta.Name)
	}
	if len(deps) != 1 || deps[0].Name != "dep" {
		t.Errorf("expected one dependency 'dep', got %#v", deps)
	}
}

func TestResolve_InvalidLocalArchive(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "broken.tgz")
	writeFile(t, archive, "this is not a tar archive")

	_, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: archive})
	if err == nil || !strings.Contains(err.Error(), "untarring") {
		t.Fatalf("expected untar error, got %v", err)
	}
}

func TestResolve_ArchiveWithoutDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "loose.txt"), "hello")
	archive := filepath.Join(t.TempDir(), "loose.tgz")
	makeTar(t, archive, filepath.Join(dir, "loose.txt"))

	_, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: archive})
	if err == nil || !strings.Contains(err.Error(), "no directory found") {
		t.Fatalf("expected 'no directory found' error, got %v", err)
	}
}

func TestResolve_InvalidChartMetadata(t *testing.T) {
	chartDir := t.TempDir()
	writeFile(t, filepath.Join(chartDir, "Chart.yaml"), "name: [unclosed")

	_, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err == nil || !strings.Contains(err.Error(), "reading chart metadata") {
		t.Fatalf("expected metadata error, got %v", err)
	}
}

func TestResolve_InvalidRequirementsFile(t *testing.T) {
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: legacy\nversion: 1.0.0\n")
	writeFile(t, filepath.Join(chartDir, "requirements.yaml"), "dependencies: [unclosed")

	deps, meta, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Name != "legacy" || len(deps) != 0 {
		t.Errorf("expected chart with no deps, got meta=%v deps=%v", meta, deps)
	}
}

func TestResolve_InvalidLockFile(t *testing.T) {
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: locked\nversion: 1.0.0\ndependencies:\n  - name: dep\n    version: 1.0.0\n")
	writeFile(t, filepath.Join(chartDir, "Chart.lock"), "dependencies: [unclosed")

	deps, meta, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Name != "locked" || len(deps) != 1 || deps[0].Version != "1.0.0" {
		t.Errorf("expected constraint version to be used when lock is invalid, got %#v", deps)
	}
}

func TestResolve_PullsRemoteDependency(t *testing.T) {
	installFakeHelm(t, fakeHelmPullScript)
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: 1.0.0\n    repository: https://example.com/charts\n")

	deps, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 1 {
		t.Fatalf("expected 1 dependency, got %d", len(deps))
	}
	if len(deps[0].Children) != 1 || deps[0].Children[0].Name != "grandchild" {
		t.Errorf("expected pulled remote child to be resolved recursively, got %#v", deps[0].Children)
	}
}

func TestResolve_PullsOCIDependency(t *testing.T) {
	installFakeHelm(t, fakeHelmPullScript)
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: 1.0.0\n    repository: oci://registry.example.com/charts\n")

	deps, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 1 || len(deps[0].Children) != 1 {
		t.Fatalf("expected OCI child to resolve, got %#v", deps)
	}
}

func TestResolve_RemotePullFailureIsNonFatal(t *testing.T) {
	installFakeHelm(t, "exit 1")
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: child\n    version: 1.0.0\n    repository: https://example.com/charts\n")

	deps, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("expected remote child pull failure to be non-fatal, got %v", err)
	}
	if len(deps) != 1 || len(deps[0].Children) != 0 {
		t.Fatalf("expected unresolved child, got %#v", deps)
	}
}

func TestResolve_RemoteChartSuccess(t *testing.T) {
	installFakeHelm(t, fakeHelmPullScript)

	_, meta, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: "example.com/charts/mychart:1.2.3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Name != "mychart" {
		t.Errorf("expected pulled chart name 'mychart', got %q", meta.Name)
	}
}

func TestResolve_RemoteChartWithoutVersion(t *testing.T) {
	installFakeHelm(t, fakeHelmPullScript)

	_, meta, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: "example.com/charts/mychart"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta.Name != "mychart" {
		t.Errorf("expected pulled chart name 'mychart', got %q", meta.Name)
	}
}

func TestResolve_RemoteChartFailure(t *testing.T) {
	installFakeHelm(t, "exit 1")

	_, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: "example.com/charts/mychart"})
	if err == nil || !strings.Contains(err.Error(), "pulling remote chart") {
		t.Fatalf("expected remote pull error, got %v", err)
	}
}

func TestResolve_MissingFileDependencyIsSkipped(t *testing.T) {
	chartDir := t.TempDir()
	writeChart(t, chartDir, "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: missing\n    version: 1.0.0\n    repository: file://../does-not-exist\n")

	deps, _, err := resolver.Resolve(resolver.ResolveConfig{ChartPath: chartDir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 1 || len(deps[0].Children) != 0 {
		t.Fatalf("expected missing file dependency to be skipped, got %#v", deps)
	}
}
