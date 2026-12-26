package resolver_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senet/helm-map/internal/engine/resolver"
)

type archiveEntry struct {
	name string
	body string
	link string // makes the entry a symlink to this target
}

func packChart(t *testing.T, entries ...archiveEntry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.link != "" {
			header.Typeflag, header.Linkname, header.Size = tar.TypeSymlink, e.link, 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("writing tar header: %v", err)
		}
		if e.link == "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("writing tar entry: %v", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("closing tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("closing gzip: %v", err)
	}
	return buf.String()
}

func chartYAML(name, version string, deps ...string) string {
	s := "apiVersion: v2\nname: " + name + "\nversion: " + version + "\n"
	if len(deps) > 0 {
		s += "dependencies:\n"
	}
	for _, dep := range deps {
		s += "  - name: " + dep + "\n    version: 1.0.0\n"
	}
	return s
}

// resolveWithWarnings resolves chartDir and returns the warnings it raised.
func resolveWithWarnings(t *testing.T, chartDir string, dryRun bool) ([]resolver.ResolvedDep, []string) {
	t.Helper()
	var warnings []string
	deps, _, err := resolver.Resolve(resolver.ResolveConfig{
		ChartPath: chartDir,
		DryRun:    dryRun,
		Warn:      func(message string) { warnings = append(warnings, message) },
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return deps, warnings
}

func childNames(deps []resolver.ResolvedDep) string {
	var names []string
	for _, d := range deps {
		names = append(names, d.Name)
	}
	return strings.Join(names, ",")
}

const remoteChild = "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: redis\n    version: ^1.0.0\n    repository: https://example.com/charts\n"

func TestResolve_PackagedSubchart(t *testing.T) {
	// Pulling must not be needed when charts/ already has the archive.
	installFakeHelm(t, "echo 'Error: helm must not run' >&2; exit 1")
	chartDir := t.TempDir()
	writeFile(t, filepath.Join(chartDir, "Chart.yaml"), remoteChild)
	nested := packChart(t, archiveEntry{name: "common/Chart.yaml", body: chartYAML("common", "1.0.0", "leaf")},
		archiveEntry{name: "common/charts/leaf/Chart.yaml", body: chartYAML("leaf", "1.0.0")})
	writeFile(t, filepath.Join(chartDir, "charts", "redis-1.2.3.tgz"), packChart(t,
		archiveEntry{name: "redis/Chart.yaml", body: chartYAML("redis", "1.2.3", "common")},
		archiveEntry{name: "redis/charts/common-1.0.0.tgz", body: nested}))

	deps, warnings := resolveWithWarnings(t, chartDir, false)
	if len(deps) != 1 || childNames(deps[0].Children) != "common" || childNames(deps[0].Children[0].Children) != "leaf" {
		t.Fatalf("expected redis > common > leaf, got %#v", deps)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %q", warnings)
	}
}

func TestResolve_PackagedSubchartMatchesChartName(t *testing.T) {
	chartDir := t.TempDir()
	writeFile(t, filepath.Join(chartDir, "Chart.yaml"), remoteChild)
	writeFile(t, filepath.Join(chartDir, "charts", "redis-ha-1.0.0.tgz"),
		packChart(t, archiveEntry{name: "redis-ha/Chart.yaml", body: chartYAML("redis-ha", "1.0.0", "wrong")}))
	writeFile(t, filepath.Join(chartDir, "charts", "renamed.tgz"),
		packChart(t, archiveEntry{name: "redis/Chart.yaml", body: chartYAML("redis", "1.0.0", "right")}))

	deps, _ := resolveWithWarnings(t, chartDir, true)
	if got := childNames(deps[0].Children); got != "right" {
		t.Fatalf("expected the chart named redis, got children %q", got)
	}
}

func TestResolve_PackagedSubchartUsesLockedVersion(t *testing.T) {
	lock := func(version string) string {
		return "dependencies:\n  - name: redis\n    version: " + version + "\n    repository: https://example.com/charts\n"
	}
	for _, tc := range []struct{ name, locked, children, warning string }{
		{"match", "1.1.0", "new", ""},
		{"stale archives", "1.2.0", "", "doesn't match the locked version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chartDir := t.TempDir()
			writeFile(t, filepath.Join(chartDir, "Chart.yaml"), remoteChild)
			writeFile(t, filepath.Join(chartDir, "Chart.lock"), lock(tc.locked))
			writeFile(t, filepath.Join(chartDir, "charts", "redis-1.0.0.tgz"),
				packChart(t, archiveEntry{name: "redis/Chart.yaml", body: chartYAML("redis", "1.0.0", "old")}))
			writeFile(t, filepath.Join(chartDir, "charts", "redis-1.1.0.tgz"),
				packChart(t, archiveEntry{name: "redis/Chart.yaml", body: chartYAML("redis", "1.1.0", "new")},
					archiveEntry{name: "redis/charts/new/Chart.yaml", body: chartYAML("new", "1.0.0")}))

			deps, warnings := resolveWithWarnings(t, chartDir, true)
			if got := childNames(deps[0].Children); got != tc.children {
				t.Errorf("expected children %q, got %q", tc.children, got)
			}
			if got := strings.Join(warnings, "\n"); (got == "") != (tc.warning == "") || !strings.Contains(got, tc.warning) {
				t.Errorf("expected warning containing %q, got %q", tc.warning, got)
			}
		})
	}
}

func TestResolve_PackagedSubchartIgnoresUnsafeEntries(t *testing.T) {
	outside := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(outside, "a"))
	if err := os.MkdirAll(filepath.Join(outside, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	chartDir := t.TempDir()
	writeFile(t, filepath.Join(chartDir, "Chart.yaml"), remoteChild)
	writeFile(t, filepath.Join(chartDir, "charts", "redis-1.0.0.tgz"), packChart(t,
		archiveEntry{name: "redis/../../../Chart.yaml", body: chartYAML("redis", "1.0.0", "escaped")},
		archiveEntry{name: "redis/charts/evil", link: outside},
		archiveEntry{name: "redis/charts/evil/Chart.yaml", body: chartYAML("evil", "1.0.0")},
		archiveEntry{name: "redis/Chart.yaml", body: chartYAML("redis", "1.0.0", "evil")}))

	deps, _ := resolveWithWarnings(t, chartDir, true)
	if got := childNames(deps[0].Children); got != "evil" {
		t.Fatalf("expected the chart's own metadata, got children %q", got)
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("archive wrote outside its directory: %v", entries)
	}
	if left, _ := os.ReadDir(filepath.Join(outside, "a")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestResolve_WarnsWhenChartCannotBeLoaded(t *testing.T) {
	local := strings.Replace(remoteChild, "https://example.com/charts", "file://../redis", 1)
	for _, tc := range []struct {
		name, chart, helm, archive string
		dryRun                     bool
		want                       string
	}{
		{name: "failed pull", chart: remoteChild, helm: "echo 'Error: no such host' >&2; exit 1", want: "pulling it: no such host"},
		{name: "silent failed pull", chart: remoteChild, helm: "exit 3", want: "pulling it: exit status 3"},
		{name: "corrupt archive", chart: remoteChild, archive: "not gzip", dryRun: true, want: "reading charts/redis-1.0.0.tgz"},
		{name: "missing local chart", chart: local, want: "not found in charts/"},
		{name: "dry run", chart: remoteChild, dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.helm != "" {
				installFakeHelm(t, tc.helm)
			}
			chartDir := t.TempDir()
			writeFile(t, filepath.Join(chartDir, "Chart.yaml"), tc.chart)
			if tc.archive != "" {
				writeFile(t, filepath.Join(chartDir, "charts", "redis-1.0.0.tgz"), tc.archive)
			}
			deps, warnings := resolveWithWarnings(t, chartDir, tc.dryRun)
			if len(deps) != 1 {
				t.Fatalf("expected the dependency itself to be listed, got %#v", deps)
			}
			if tc.want == "" {
				if len(warnings) != 0 {
					t.Errorf("unexpected warnings: %q", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], tc.want) || !strings.Contains(warnings[0], "redis ^1.0.0") {
				t.Errorf("expected one warning about redis containing %q, got %q", tc.want, warnings)
			}
		})
	}
}

func TestResolve_SameChartInTwoVersions(t *testing.T) {
	dep := func(alias, version string) string {
		return "  - name: redis\n    alias: " + alias + "\n    version: " + version + "\n    repository: https://example.com/charts\n"
	}
	entry := func(version string) string {
		return "  - name: redis\n    version: " + version + "\n    repository: https://example.com/charts\n"
	}
	parent := "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n" + dep("cache", "^1.0.0") + dep("queue", "^2.0.0")

	for _, tc := range []struct {
		name, lock string
		unpackOld  bool
		want       string
	}{
		{name: "locked", lock: entry("1.5.0") + entry("2.5.0"), want: "cache 1.5.0 old, queue 2.5.0 new"},
		{name: "one unpacked", lock: entry("1.5.0") + entry("2.5.0"), unpackOld: true, want: "cache 1.5.0 old, queue 2.5.0 new"},
		// The lock predates the second dependency, so its range is shown.
		{name: "stale lock", lock: entry("1.5.0"), want: "cache 1.5.0 old, queue ^2.0.0 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chartDir := t.TempDir()
			writeFile(t, filepath.Join(chartDir, "Chart.yaml"), parent)
			writeFile(t, filepath.Join(chartDir, "Chart.lock"), "dependencies:\n"+tc.lock)
			for version, child := range map[string]string{"1.5.0": "old", "2.5.0": "new"} {
				metadata := chartYAML("redis", version, child)
				if tc.unpackOld && child == "old" {
					writeFile(t, filepath.Join(chartDir, "charts", "redis", "Chart.yaml"), metadata)
					continue
				}
				writeFile(t, filepath.Join(chartDir, "charts", "redis-"+version+".tgz"),
					packChart(t, archiveEntry{name: "redis/Chart.yaml", body: metadata}))
			}

			deps, _ := resolveWithWarnings(t, chartDir, true)
			var got []string
			for _, d := range deps {
				got = append(got, d.Alias+" "+d.Version+" "+childNames(d.Children))
			}
			if joined := strings.Join(got, ", "); joined != tc.want {
				t.Errorf("expected %q, got %q", tc.want, joined)
			}
		})
	}
}
