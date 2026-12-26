package resolver

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxExtractedBytes caps how much one packaged subchart may unpack to, so a
// corrupt or hostile archive can't fill the disk. Helm uses the same limit.
const maxExtractedBytes = 100 << 20

// packagedChart is a chart archive found in a parent chart's charts/ directory.
type packagedChart struct {
	path    string
	version string
}

// findPackagedCharts returns the archives in parentPath/charts whose chart name
// is name. It reads the name from each archive's Chart.yaml, as Helm does,
// because file names are ambiguous: redis-ha-1.0.0.tgz is not the redis chart.
// Unreadable archives that could be the requested chart, judged by file name,
// are returned as errors.
func findPackagedCharts(parentPath, name string) ([]packagedChart, []error) {
	chartsDir := filepath.Join(parentPath, "charts")
	entries, err := os.ReadDir(chartsDir)
	if err != nil {
		return nil, nil
	}

	var found []packagedChart
	var unreadable []error
	for _, entry := range entries {
		file := entry.Name()
		// Helm skips names that start with "." or "_".
		if entry.IsDir() || filepath.Ext(file) != ".tgz" || strings.HasPrefix(file, ".") || strings.HasPrefix(file, "_") {
			continue
		}
		archivePath := filepath.Join(chartsDir, file)
		meta, err := readArchiveMetadata(archivePath)
		if err != nil {
			if strings.HasPrefix(file, name+"-") {
				unreadable = append(unreadable, fmt.Errorf("reading charts/%s: %w", file, err))
			}
			continue
		}
		if meta.Name == name {
			found = append(found, packagedChart{path: archivePath, version: meta.Version})
		}
	}
	return found, unreadable
}

// readArchiveMetadata reads the top-level Chart.yaml of a chart archive.
func readArchiveMetadata(archivePath string) (*ChartMetadata, error) {
	var meta *ChartMetadata
	err := walkArchive(archivePath, func(name string, r io.Reader) error {
		if name != "Chart.yaml" {
			return nil
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		meta = &ChartMetadata{}
		if err := yaml.Unmarshal(data, meta); err != nil {
			return fmt.Errorf("parsing Chart.yaml: %w", err)
		}
		return errStopWalk
	})
	if err != nil {
		return nil, err
	}
	if meta == nil {
		return nil, errors.New("no Chart.yaml in archive")
	}
	return meta, nil
}

// extractChart unpacks the files needed to resolve dependencies into destDir:
// chart metadata, lock files and nested subchart archives.
func extractChart(archivePath, destDir string) error {
	return walkArchive(archivePath, func(name string, r io.Reader) error {
		switch path.Base(name) {
		case "Chart.yaml", "Chart.lock", "requirements.yaml":
		default:
			if path.Ext(name) != ".tgz" || path.Base(path.Dir(name)) != "charts" {
				return nil
			}
		}

		target := filepath.Join(destDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, r); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

var (
	errStopWalk        = errors.New("stop walking archive")
	errArchiveTooLarge = fmt.Errorf("archive unpacks to more than %d MiB", maxExtractedBytes>>20)
)

// walkArchive calls fn for each regular file in a chart archive, with its path
// relative to the archive's chart directory. Links and paths that would leave
// the chart directory are skipped.
func walkArchive(archivePath string, fn func(name string, r io.Reader) error) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()

	limited := &io.LimitedReader{R: gz, N: maxExtractedBytes}
	tr := tar.NewReader(limited)
	for {
		header, err := tr.Next()
		if err != nil {
			if limited.N <= 0 {
				return errArchiveTooLarge
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		// Archive entries look like <chart>/Chart.yaml.
		_, name, ok := strings.Cut(strings.TrimPrefix(header.Name, "./"), "/")
		if !ok || !filepath.IsLocal(filepath.FromSlash(name)) {
			continue
		}
		if err := fn(path.Clean(name), tr); err != nil {
			if errors.Is(err, errStopWalk) {
				return nil
			}
			if limited.N <= 0 {
				return errArchiveTooLarge
			}
			return err
		}
	}
}
