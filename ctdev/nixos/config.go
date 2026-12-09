// Package nixos owns ctdev's generated NixOS module, the local configuration
// that locates it, and the rebuild that activates it.
package nixos

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/secretfile"
)

// Config locates the flake checkout, its nixosConfigurations entry, and the
// generated module relative to the checkout.
type Config struct {
	Flake  string `json:"flake"`
	Host   string `json:"host"`
	Module string `json:"module"`
}

// MissingConfigError tells the caller how to set up a machine with no config.
type MissingConfigError struct{}

func (MissingConfigError) Error() string {
	return "NixOS configuration is missing. Run ctdev configure nixos --flake <dir>"
}

func configPath() (string, error) {
	home := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(home) {
		dir, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(dir, ".config")
	}
	return filepath.Join(home, "ctdev", "nixos.json"), nil
}

// Resolve fills defaults and makes the flake path independent of the cwd from
// which install, uninstall, or the rebuild will be run.
func (cfg Config) Resolve() (Config, error) {
	if cfg.Flake == "" {
		return Config{}, errors.New("--flake must name the NixOS flake checkout")
	}
	var err error
	cfg.Flake, err = filepath.Abs(cfg.Flake)
	if err != nil {
		return Config{}, err
	}
	if strings.Contains(cfg.Flake, "#") {
		return Config{}, errors.New("--flake path cannot contain # because it separates the host from the checkout")
	}
	if cfg.Host == "" {
		cfg.Host, err = os.Hostname()
		if err != nil {
			return Config{}, err
		}
	}
	if cfg.Host == "" || cfg.Host == "." || cfg.Host == ".." || strings.ContainsAny(cfg.Host, "/\\#") {
		return Config{}, errors.New("--host must name one nixosConfigurations entry")
	}
	if cfg.Module == "" {
		cfg.Module = filepath.Join("hosts", cfg.Host, "ctdev.nix")
	}
	cfg.Module = filepath.Clean(cfg.Module)
	if cfg.Module == "." || !filepath.IsLocal(cfg.Module) {
		return Config{}, errors.New("--module must be a file path relative to the flake checkout")
	}
	return cfg, nil
}

// LoadConfig reads the NixOS settings or returns MissingConfigError.
func LoadConfig() (Config, error) {
	path, err := configPath()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, MissingConfigError{}
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	return cfg.Resolve()
}

// SaveConfig stores the resolved paths and host for future invocations.
func SaveConfig(cfg Config) error {
	cfg, err := cfg.Resolve()
	if err != nil {
		return err
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return secretfile.WriteAtomic(path, append(data, '\n'), 0o600)
}
