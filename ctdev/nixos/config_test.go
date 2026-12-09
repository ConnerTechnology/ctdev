package nixos

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMissingConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := LoadConfig()
	var missing MissingConfigError
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "ctdev configure nixos --flake <dir>") {
		t.Errorf("LoadConfig error = %v, want a typed error with the configure command", err)
	}
}

func TestSaveAndLoadConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := Config{Flake: t.TempDir(), Host: "example-host"}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Module = filepath.Join("hosts", "example-host", "ctdev.nix")
	got, err := LoadConfig()
	if err != nil || got != cfg {
		t.Errorf("LoadConfig = %+v, %v, want %+v", got, err, cfg)
	}
}

func TestRebuildArgs(t *testing.T) {
	cfg := Config{Flake: "/home/example-user/nixos-config", Host: "example-host"}
	want := []string{"nixos-rebuild", "test", "--flake", "/home/example-user/nixos-config#example-host"}
	if got := RebuildArgs(cfg); !slices.Equal(got, want) {
		t.Errorf("RebuildArgs = %q, want %q", got, want)
	}
}
