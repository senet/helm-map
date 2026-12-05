package config

import (
	"testing"

	"github.com/spf13/viper"
)

func TestDocumentedEnvironmentVariableNames(t *testing.T) {
	t.Setenv("HELM_MAP_WITH_IMAGES", "true")
	t.Setenv("HELM_MAP_DRY_RUN", "true")
	t.Setenv("HELM_MAP_KUBE_CONTEXT", "test-context")
	viper.Reset()
	InitViper()
	t.Cleanup(viper.Reset)

	cfg := Load()
	if !cfg.WithImages || !cfg.DryRun || cfg.KubeContext != "test-context" {
		t.Fatalf("documented environment variables were not loaded: %#v", cfg)
	}
}

func TestDefaults(t *testing.T) {
	t.Setenv("HELM_NAMESPACE", "from-env")
	cfg := Defaults()
	if cfg.Output != "terminal" {
		t.Errorf("expected default output 'terminal', got %q", cfg.Output)
	}
	if cfg.Depth != 0 {
		t.Errorf("expected default depth 0, got %d", cfg.Depth)
	}
	if cfg.Namespace != "from-env" {
		t.Errorf("expected namespace from HELM_NAMESPACE, got %q", cfg.Namespace)
	}
}
