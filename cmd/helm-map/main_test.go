package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senet/helm-map/internal/engine/resolver"
	"github.com/spf13/viper"
)

const testdataDir = "../../testdata"

// runCLI executes the command tree in-process, returning stdout, stderr and the
// exit code. Viper is reset between invocations so flag/env state cannot leak
// across tests.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	viper.Reset()
	t.Setenv("HELM_DATA_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := execute(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func TestExecute_Version(t *testing.T) {
	out, errOut, code := runCLI(t, "version")
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
	}
	if !strings.Contains(out, "helm-map dev") {
		t.Errorf("expected version output, got %q", out)
	}
}

func TestExecute_ChartFormats(t *testing.T) {
	chart := filepath.Join(testdataDir, "no-deps-chart")
	for _, tc := range []struct {
		format string
		want   string
	}{
		{"terminal", "no-deps-chart"},
		{"dot", "no-deps-chart"},
		{"svg", "<svg"},
		{"json", "no-deps-chart"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out, errOut, code := runCLI(t, "chart", chart, "-o", tc.format)
			if code != 0 {
				t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("expected %q in %s output, got %q", tc.want, tc.format, out)
			}
		})
	}
}

func TestExecute_ChartJSONIsValid(t *testing.T) {
	out, errOut, code := runCLI(t, "chart", filepath.Join(testdataDir, "multi-level-chart"), "--dry-run", "-o", "json")
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("expected valid JSON, got error %v", err)
	}
	if parsed["version"] != "1" {
		t.Errorf("expected schema version 1, got %v", parsed["version"])
	}
}

func TestExecute_WarnsOnStderr(t *testing.T) {
	chart := t.TempDir()
	metadata := "apiVersion: v2\nname: parent\nversion: 1.0.0\ndependencies:\n  - name: missing\n    version: 1.0.0\n    repository: file://../missing\n"
	if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"chart", "deps"} {
		t.Run(command, func(t *testing.T) {
			out, errOut, code := runCLI(t, command, chart, "-o", "json")
			if code != 0 {
				t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
			}
			if !json.Valid([]byte(out)) {
				t.Errorf("expected valid JSON on stdout, got %q", out)
			}
			if !strings.HasPrefix(errOut, "Warning: couldn't load chart missing 1.0.0") {
				t.Errorf("expected a warning on stderr, got %q", errOut)
			}
		})
	}
}

func TestExecute_ChartUnsupportedFormat(t *testing.T) {
	_, errOut, code := runCLI(t, "chart", filepath.Join(testdataDir, "no-deps-chart"), "-o", "yaml")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unsupported format")
	}
	if !strings.Contains(errOut, "unsupported output format") {
		t.Errorf("expected unsupported format error, got %q", errOut)
	}
}

func TestExecute_ChartResolveError(t *testing.T) {
	chart := t.TempDir()
	if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("::: not yaml :::"), 0o644); err != nil {
		t.Fatalf("writing invalid chart: %v", err)
	}
	_, errOut, code := runCLI(t, "chart", chart)
	if code == 0 {
		t.Fatal("expected non-zero exit code for invalid chart")
	}
	if !strings.Contains(errOut, "resolving dependencies") {
		t.Errorf("expected resolve error, got %q", errOut)
	}
}

func TestExecute_DepsTerminal(t *testing.T) {
	out, errOut, code := runCLI(t, "deps", filepath.Join(testdataDir, "multi-level-chart"), "--dry-run")
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
	}
	for _, want := range []string{"NAME", "VERSION", "REPOSITORY", "backend", "frontend", "redis", "redis.enabled"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected deps table to contain %q, got:\n%s", want, out)
		}
	}
}

func TestExecute_DepsJSON(t *testing.T) {
	out, errOut, code := runCLI(t, "deps", filepath.Join(testdataDir, "multi-level-chart"), "--dry-run", "-o", "json")
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut)
	}
	var flat []flatDep
	if err := json.Unmarshal([]byte(out), &flat); err != nil {
		t.Fatalf("expected valid JSON array, got error %v", err)
	}
	if len(flat) == 0 {
		t.Fatal("expected at least one dependency")
	}
	var found bool
	for _, d := range flat {
		if d.Name == "redis" {
			found = true
			if len(d.Tags) != 1 || d.Tags[0] != "cache" {
				t.Errorf("expected redis tags [cache], got %v", d.Tags)
			}
		}
	}
	if !found {
		t.Error("expected flattened output to include redis")
	}
}

func TestExecute_DepsUnsupportedFormat(t *testing.T) {
	_, errOut, code := runCLI(t, "deps", filepath.Join(testdataDir, "no-deps-chart"), "-o", "dot")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unsupported deps format")
	}
	if !strings.Contains(errOut, "unsupported output format") {
		t.Errorf("expected unsupported format error, got %q", errOut)
	}
}

func TestExecute_DepsResolveError(t *testing.T) {
	chart := t.TempDir()
	if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("[not: valid"), 0o644); err != nil {
		t.Fatalf("writing invalid chart: %v", err)
	}
	_, errOut, code := runCLI(t, "deps", chart)
	if code == 0 {
		t.Fatal("expected non-zero exit code for invalid chart")
	}
	if !strings.Contains(errOut, "resolving dependencies") {
		t.Errorf("expected resolve error, got %q", errOut)
	}
}

func TestExecute_PhaseTwoStubs(t *testing.T) {
	cases := [][]string{
		{"release", "my-release"},
		{"live"},
		{"push"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			_, errOut, code := runCLI(t, args...)
			if code == 0 {
				t.Fatalf("expected non-zero exit code for stub %v", args)
			}
			if !strings.Contains(errOut, "not yet implemented") {
				t.Errorf("expected 'not yet implemented' error, got %q", errOut)
			}
		})
	}
}

func TestExecute_InvalidFlag(t *testing.T) {
	_, errOut, code := runCLI(t, "chart", "whatever", "--nope")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unknown flag")
	}
	if errOut == "" {
		t.Error("expected an error message for unknown flag")
	}
}

func TestNewRootCmd_FlagsAndSubcommands(t *testing.T) {
	viper.Reset()
	root := newRootCmd()

	for _, name := range []string{"chart", "deps", "release", "live", "push", "version"} {
		if _, _, err := root.Find([]string{name}); err != nil {
			t.Errorf("expected subcommand %q to be registered: %v", name, err)
		}
	}

	for _, name := range []string{"output", "depth", "with-images", "dry-run", "namespace", "kubeconfig", "kube-context"} {
		flag := root.PersistentFlags().Lookup(name)
		if flag == nil {
			t.Errorf("expected persistent flag %q", name)
			continue
		}
		if name == "with-images" && !flag.Hidden {
			t.Error("expected with-images flag to be hidden")
		}
	}
}

func TestFlattenDeps_Nested(t *testing.T) {
	deps := []resolver.ResolvedDep{
		{
			Name: "parent",
			Children: []resolver.ResolvedDep{
				{Name: "child", Tags: []string{"a", "b"}},
			},
		},
	}
	flat := flattenDeps(deps)
	if len(flat) != 2 {
		t.Fatalf("expected 2 flattened deps, got %d", len(flat))
	}
	if flat[1].Name != "child" || len(flat[1].Tags) != 2 {
		t.Errorf("unexpected flattened child: %#v", flat[1])
	}
}
