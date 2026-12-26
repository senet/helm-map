// Package resolver implements Helm chart dependency resolution by parsing
// Chart.yaml, Chart.lock, and requirements.yaml files.
package resolver

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrDependencyCycle is returned when a chart appears again in its active
// dependency ancestry.
var ErrDependencyCycle = errors.New("cyclic chart dependency")

// ResolveConfig holds configuration for dependency resolution.
type ResolveConfig struct {
	ChartPath       string
	MaxDepth        int  // 0 = unlimited
	IncludeOptional bool // retained for API compatibility; conditions are displayed, not evaluated
	DryRun          bool // do not pull remote charts while resolving children
}

// ResolvedDep represents a single resolved chart dependency.
type ResolvedDep struct {
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	Repository string        `json:"repository"`
	Condition  string        `json:"condition,omitempty"`
	Tags       []string      `json:"tags,omitempty"`
	Alias      string        `json:"alias,omitempty"`
	Children   []ResolvedDep `json:"children,omitempty"`
}

// ChartMetadata is a minimal representation of Chart.yaml.
type ChartMetadata struct {
	APIVersion   string       `yaml:"apiVersion"`
	Name         string       `yaml:"name"`
	Version      string       `yaml:"version"`
	Dependencies []Dependency `yaml:"dependencies"`
}

// Dependency represents a single entry in the Chart.yaml dependencies block.
type Dependency struct {
	Name       string   `yaml:"name"`
	Version    string   `yaml:"version"`
	Repository string   `yaml:"repository"`
	Condition  string   `yaml:"condition"`
	Tags       []string `yaml:"tags"`
	Alias      string   `yaml:"alias"`
}

// LockFile represents Chart.lock.
type LockFile struct {
	Dependencies []LockDep `yaml:"dependencies"`
	Digest       string    `yaml:"digest"`
	Generated    string    `yaml:"generated"`
}

// LockDep represents a single locked dependency entry.
type LockDep struct {
	Name       string `yaml:"name"`
	Version    string `yaml:"version"`
	Repository string `yaml:"repository"`
}

// Resolve recursively resolves chart dependencies starting from cfg.ChartPath.
// If the path is not a local directory, it attempts to fetch it as a remote chart.
func Resolve(cfg ResolveConfig) ([]ResolvedDep, *ChartMetadata, error) {
	chartPath := cfg.ChartPath

	// Check if the path is a local directory
	info, err := os.Stat(chartPath)
	if err == nil && info.IsDir() {
		return resolveAt(chartPath, cfg.MaxDepth, 0, cfg.DryRun, make(map[string]bool))
	}

	tempDir, tmpErr := os.MkdirTemp("", "helm-map-*")
	if tmpErr != nil {
		return nil, nil, fmt.Errorf("creating temp dir: %w", tmpErr)
	}
	// Note: since we might resolve recursively, we need to carefully manage the temp dir.
	// But actually, resolveAt reads everything into memory (ResolvedDep, ChartMetadata),
	// so the temp dir can be cleaned up after resolveAt returns.
	defer os.RemoveAll(tempDir)

	if err == nil && !info.IsDir() {
		// It's a local file, try to extract it
		cmd := exec.Command("tar", "-xzf", chartPath, "-C", tempDir)
		if output, tarErr := cmd.CombinedOutput(); tarErr != nil {
			return nil, nil, fmt.Errorf("untarring local chart archive %s: %w\n%s", chartPath, tarErr, string(output))
		}

		entries, dirErr := os.ReadDir(tempDir)
		if dirErr != nil || len(entries) == 0 {
			return nil, nil, fmt.Errorf("could not find chart directory in archive")
		}

		for _, entry := range entries {
			if entry.IsDir() {
				return resolveAt(filepath.Join(tempDir, entry.Name()), cfg.MaxDepth, 0, cfg.DryRun, make(map[string]bool))
			}
		}
		return nil, nil, fmt.Errorf("no directory found inside chart archive %s", chartPath)
	}

	// It's not a local path, attempt to pull it as a remote chart
	ref, version := splitChartRef(chartPath)

	args := []string{"pull", ref, "--untar", "--untardir", tempDir}
	if version != "" {
		args = append(args, "--version", version)
	}

	cmd := exec.Command("helm", args...)
	if output, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
		return nil, nil, fmt.Errorf("pulling remote chart %s: %w\n%s", chartPath, cmdErr, string(output))
	}

	// The untarred chart will be in tempDir/<chart-name>
	nameParts := strings.Split(ref, "/")
	chartName := nameParts[len(nameParts)-1]

	return resolveAt(filepath.Join(tempDir, chartName), cfg.MaxDepth, 0, cfg.DryRun, make(map[string]bool))
}

func resolveAt(chartPath string, maxDepth, currentDepth int, dryRun bool, ancestors map[string]bool) ([]ResolvedDep, *ChartMetadata, error) {
	canonicalPath, err := filepath.Abs(chartPath)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving chart path: %w", err)
	}
	if resolvedPath, evalErr := filepath.EvalSymlinks(canonicalPath); evalErr == nil {
		canonicalPath = resolvedPath
	}
	if ancestors[canonicalPath] {
		return nil, nil, fmt.Errorf("%w at %s", ErrDependencyCycle, canonicalPath)
	}
	ancestors[canonicalPath] = true
	defer delete(ancestors, canonicalPath)

	meta, err := readChartMetadata(chartPath)
	if err != nil {
		return nil, nil, fmt.Errorf("reading chart metadata at %s: %w", chartPath, err)
	}

	deps := meta.Dependencies
	if len(deps) == 0 {
		// Try legacy requirements.yaml.
		deps, _ = readRequirements(chartPath)
	}

	if len(deps) == 0 {
		return nil, meta, nil
	}

	// Try to read lock file for pinned versions.
	lock, _ := readLockFile(chartPath)
	lockMap := buildLockMap(lock)

	var resolved []ResolvedDep
	for _, dep := range deps {
		rd := ResolvedDep{
			Name:       dep.Name,
			Version:    resolveVersion(dep, lockMap),
			Repository: dep.Repository,
			Condition:  dep.Condition,
			Tags:       dep.Tags,
			Alias:      dep.Alias,
		}

		// Recurse into children if depth allows.
		if maxDepth == 0 || currentDepth+1 < maxDepth {
			childPath, cleanup := findChildChartPath(chartPath, dep, rd.Version, dryRun)
			if childPath != "" {
				children, _, err := resolveAt(childPath, maxDepth, currentDepth+1, dryRun, ancestors)
				cleanup()
				if errors.Is(err, ErrDependencyCycle) {
					return nil, nil, err
				}
				if err == nil {
					rd.Children = children
				}
			}
		}

		resolved = append(resolved, rd)
	}

	return resolved, meta, nil
}

// splitChartRef separates the conventional repo/chart:version form without
// corrupting URL schemes, OCI references, or registry ports. Helm natively
// understands tags embedded in URL and OCI references, so those are passed
// through unchanged.
func splitChartRef(ref string) (string, string) {
	if strings.Contains(ref, "://") {
		return ref, ""
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, ""
}

func readChartMetadata(chartPath string) (*ChartMetadata, error) {
	data, err := os.ReadFile(filepath.Join(chartPath, "Chart.yaml"))
	if err != nil {
		return nil, err
	}
	var meta ChartMetadata
	if err := yaml.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parsing Chart.yaml: %w", err)
	}
	return &meta, nil
}

func readRequirements(chartPath string) ([]Dependency, error) {
	data, err := os.ReadFile(filepath.Join(chartPath, "requirements.yaml"))
	if err != nil {
		return nil, err
	}
	var reqs struct {
		Dependencies []Dependency `yaml:"dependencies"`
	}
	if err := yaml.Unmarshal(data, &reqs); err != nil {
		return nil, err
	}
	return reqs.Dependencies, nil
}

func readLockFile(chartPath string) (*LockFile, error) {
	data, err := os.ReadFile(filepath.Join(chartPath, "Chart.lock"))
	if err != nil {
		return nil, err
	}
	var lock LockFile
	if err := yaml.Unmarshal(data, &lock); err != nil {
		return nil, err
	}
	return &lock, nil
}

func buildLockMap(lock *LockFile) map[string]LockDep {
	m := make(map[string]LockDep)
	if lock == nil {
		return m
	}
	for _, d := range lock.Dependencies {
		m[d.Name] = d
	}
	return m
}

func resolveVersion(dep Dependency, lockMap map[string]LockDep) string {
	if locked, ok := lockMap[dep.Name]; ok {
		return locked.Version
	}
	// Fall back to the constraint as the "resolved" version.
	return dep.Version
}

func findChildChartPath(parentPath string, dep Dependency, lockedVersion string, dryRun bool) (string, func()) {
	noCleanup := func() {}
	// Check for file:// local dependency.
	if len(dep.Repository) > 7 && dep.Repository[:7] == "file://" {
		rel := dep.Repository[7:]
		abs := filepath.Join(parentPath, rel)
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs, noCleanup
		}
	}

	// Check for unpacked subchart in charts/ directory. Helm matches a
	// dependency by its chart name, so an aliased chart normally lives in
	// charts/<name>. Fall back to charts/<alias> for charts unpacked that way.
	subchartNames := []string{dep.Name}
	if dep.Alias != "" {
		subchartNames = append(subchartNames, dep.Alias)
	}
	for _, name := range subchartNames {
		subPath := filepath.Join(parentPath, "charts", name)
		if info, err := os.Stat(subPath); err == nil && info.IsDir() {
			return subPath, noCleanup
		}
	}

	// For remote repositories (oci:// or http(s)://), attempt to pull the chart to a temp directory
	if !dryRun && dep.Repository != "" && !strings.HasPrefix(dep.Repository, "file://") {
		tempDir, err := os.MkdirTemp("", "helm-map-dep-*")
		if err != nil {
			return "", noCleanup // Silently fail to resolve remote children if temp dir fails
		}

		version := lockedVersion
		if version == "" {
			version = dep.Version
		}

		args := []string{"pull", dep.Name, "--repo", dep.Repository, "--untar", "--untardir", tempDir}

		// If it is an OCI registry, --repo is not used, the ref is the repository + name
		if strings.HasPrefix(dep.Repository, "oci://") {
			ref := dep.Repository + "/" + dep.Name
			args = []string{"pull", ref, "--untar", "--untardir", tempDir}
		}

		if version != "" {
			args = append(args, "--version", version)
		}

		cmd := exec.Command("helm", args...)
		if err := cmd.Run(); err == nil {
			return filepath.Join(tempDir, dep.Name), func() { _ = os.RemoveAll(tempDir) }
		}
		_ = os.RemoveAll(tempDir)
	}

	return "", noCleanup
}
