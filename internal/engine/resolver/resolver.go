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

	// Warn, if set, is called when a dependency's chart can't be loaded. The
	// dependency is still reported, but without its own dependencies.
	Warn func(message string)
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
		return resolveAt(chartPath, cfg, 0, make(map[string]bool))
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
				return resolveAt(filepath.Join(tempDir, entry.Name()), cfg, 0, make(map[string]bool))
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

	return resolveAt(filepath.Join(tempDir, chartName), cfg, 0, make(map[string]bool))
}

func resolveAt(chartPath string, cfg ResolveConfig, currentDepth int, ancestors map[string]bool) ([]ResolvedDep, *ChartMetadata, error) {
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
	locked := lockedVersions(deps, lock)

	var resolved []ResolvedDep
	for i, dep := range deps {
		// Without a locked version, the constraint stands in for it.
		version, isLocked := locked[i], locked[i] != ""
		if !isLocked {
			version = dep.Version
		}
		rd := ResolvedDep{
			Name:       dep.Name,
			Version:    version,
			Repository: dep.Repository,
			Condition:  dep.Condition,
			Tags:       dep.Tags,
			Alias:      dep.Alias,
		}

		// Recurse into children if depth allows.
		if cfg.MaxDepth == 0 || currentDepth+1 < cfg.MaxDepth {
			childPath, cleanup, err := findChildChartPath(chartPath, dep, version, isLocked, cfg.DryRun)
			if childPath != "" {
				rd.Children, _, err = resolveAt(childPath, cfg, currentDepth+1, ancestors)
				cleanup()
				if errors.Is(err, ErrDependencyCycle) {
					return nil, nil, err
				}
			}
			if err != nil {
				cfg.warnNotLoaded(rd, err)
			}
		}

		resolved = append(resolved, rd)
	}

	return resolved, meta, nil
}

// warnNotLoaded reports a dependency whose own dependencies are missing from
// the result.
func (cfg ResolveConfig) warnNotLoaded(dep ResolvedDep, reason error) {
	if cfg.Warn == nil {
		return
	}
	cfg.Warn(fmt.Sprintf("couldn't load chart %s %s, so its dependencies aren't shown: %s",
		dep.Name, dep.Version, strings.ReplaceAll(reason.Error(), "\n", "; ")))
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

// lockedVersions returns the locked version of each dependency, or "" where the
// lock file has none. A chart may depend on the same chart more than once under
// different aliases, and lock entries carry no alias. Helm writes them in the
// order of the dependencies, so the nth entry for a name belongs to the nth
// dependency with that name.
func lockedVersions(deps []Dependency, lock *LockFile) []string {
	versions := make([]string, len(deps))
	if lock == nil {
		return versions
	}
	byName := make(map[string][]string)
	for _, d := range lock.Dependencies {
		byName[d.Name] = append(byName[d.Name], d.Version)
	}
	for i, dep := range deps {
		if entries := byName[dep.Name]; len(entries) > 0 {
			versions[i] = entries[0]
			byName[dep.Name] = entries[1:]
		}
	}
	return versions
}

// findChildChartPath locates the chart that dep refers to: a file:// directory,
// an unpacked or packaged chart in charts/, or a remote chart that it pulls.
// The caller must call the returned cleanup function. An empty path means the
// chart wasn't found; the error then says why, or is nil when pulling was
// needed but dryRun ruled it out.
func findChildChartPath(parentPath string, dep Dependency, version string, locked, dryRun bool) (string, func(), error) {
	noCleanup := func() {}
	// Check for file:// local dependency.
	if strings.HasPrefix(dep.Repository, "file://") {
		abs := filepath.Join(parentPath, strings.TrimPrefix(dep.Repository, "file://"))
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs, noCleanup, nil
		}
	}

	// Check for unpacked subchart in charts/ directory. Helm matches a
	// dependency by its chart name, so an aliased chart normally lives in
	// charts/<name>. Fall back to charts/<alias> for charts unpacked that way.
	subchartNames := []string{dep.Name}
	if dep.Alias != "" {
		subchartNames = append(subchartNames, dep.Alias)
	}
	unpacked := ""
	for _, name := range subchartNames {
		subPath := filepath.Join(parentPath, "charts", name)
		if info, err := os.Stat(subPath); err == nil && info.IsDir() {
			unpacked = subPath
			break
		}
	}

	// Check for a packaged subchart, which is how `helm dependency build` and
	// `helm dependency update` save charts.
	archives, problems := findPackagedCharts(parentPath, dep.Name)
	archive := pickPackagedChart(archives, version, locked)

	// An unpacked chart wins, unless it's another version of a chart that is
	// also packaged in the version we need.
	if unpacked != "" && (archive == nil || !sameVersion(archive.version, version) || unpackedHasVersion(unpacked, version)) {
		return unpacked, noCleanup, nil
	}
	if archive != nil {
		dir, cleanup, err := unpackChart(archive.path)
		if err == nil {
			return dir, cleanup, nil
		}
		problems = append(problems, fmt.Errorf("unpacking charts/%s: %w", filepath.Base(archive.path), err))
	} else if len(archives) > 0 {
		problems = append(problems, fmt.Errorf("charts/%s doesn't match the locked version", filepath.Base(archives[0].path)))
	}

	// Not available locally, so pull it if it has a remote repository.
	remote := dep.Repository != "" && !strings.HasPrefix(dep.Repository, "file://")
	if remote && !dryRun {
		dir, cleanup, err := pullChart(dep, version)
		if err == nil {
			return dir, cleanup, nil
		}
		problems = append(problems, err)
	}
	if !remote {
		problems = append(problems, errors.New("not found in charts/ or at a file:// path"))
	}
	return "", noCleanup, errors.Join(problems...)
}

// pickPackagedChart chooses the archive for a dependency. With a lock file only
// the locked version will do. Without one, version may be a range such as
// ^1.2.0, so an exact match is preferred and a lone archive is accepted.
func pickPackagedChart(archives []packagedChart, version string, locked bool) *packagedChart {
	for i := range archives {
		if sameVersion(archives[i].version, version) {
			return &archives[i]
		}
	}
	if !locked && len(archives) == 1 {
		return &archives[0]
	}
	return nil
}

func sameVersion(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

func unpackedHasVersion(chartPath, version string) bool {
	meta, err := readChartMetadata(chartPath)
	return err == nil && sameVersion(meta.Version, version)
}

// unpackChart extracts a packaged chart to a temporary directory.
func unpackChart(archivePath string) (string, func(), error) {
	tempDir, err := os.MkdirTemp("", "helm-map-dep-*")
	if err != nil {
		return "", nil, err
	}
	if err := extractChart(archivePath, tempDir); err != nil {
		_ = os.RemoveAll(tempDir)
		return "", nil, err
	}
	return tempDir, func() { _ = os.RemoveAll(tempDir) }, nil
}

// pullChart downloads a remote dependency to a temporary directory.
func pullChart(dep Dependency, version string) (string, func(), error) {
	tempDir, err := os.MkdirTemp("", "helm-map-dep-*")
	if err != nil {
		return "", nil, err
	}

	args := []string{"pull", dep.Name, "--repo", dep.Repository, "--untar", "--untardir", tempDir}
	// If it is an OCI registry, --repo is not used, the ref is the repository + name
	if strings.HasPrefix(dep.Repository, "oci://") {
		args = []string{"pull", dep.Repository + "/" + dep.Name, "--untar", "--untardir", tempDir}
	}
	if version != "" {
		args = append(args, "--version", version)
	}

	if output, err := exec.Command("helm", args...).CombinedOutput(); err != nil {
		_ = os.RemoveAll(tempDir)
		return "", nil, fmt.Errorf("pulling it: %s", pullFailure(output, err))
	}
	return filepath.Join(tempDir, dep.Name), func() { _ = os.RemoveAll(tempDir) }, nil
}

// pullFailure returns the last line that helm printed, which holds its error.
func pullFailure(output []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if last := strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "Error: "); last != "" {
		return last
	}
	return err.Error()
}
