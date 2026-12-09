package component

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
)

func saveTestNixConfig(t *testing.T) nixos.Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("USER", "example-user")
	cfg := nixos.Config{Flake: t.TempDir(), Host: "example-host", Module: "hosts/example-host/ctdev.nix"}
	if err := nixos.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestRunComponentDeclaresNixOSComponents(t *testing.T) {
	cfg := saveTestNixConfig(t)
	ctx := context.Background()
	opts := ExecOpts{Stdout: io.Discard}
	names := []string{"gh", "tailscale", "zsh"}

	for _, name := range names {
		c := *FindByName(name)
		c.Detect = func() bool { return false }
		c.GoInstall = func(context.Context, ExecOpts) error {
			t.Fatal("ran GoInstall before the declaration was activated")
			return nil
		}
		result := runComponent(ctx, &c, opts, "nix", true)
		if result.Err != nil || result.Skipped || !result.NeedsRebuild || !result.NixChange.Changed {
			t.Fatalf("install %s = %+v", name, result)
		}
		retry := runComponent(ctx, &c, opts, "nix", true)
		if retry.Err != nil || retry.Skipped || !retry.NeedsRebuild || retry.NixChange.Changed {
			t.Fatalf("install %s before rebuild = %+v", name, retry)
		}
	}

	modulePath := filepath.Join(cfg.Flake, cfg.Module)
	module, err := os.ReadFile(modulePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"    gh\n", "services.tailscale.enable = true;", "programs.zsh.enable = true;",
		"users.users.example-user.shell = lib.mkDefault pkgs.zsh;"} {
		if !strings.Contains(string(module), want) {
			t.Errorf("generated module is missing %q:\n%s", want, module)
		}
	}
	if got := nixos.Parse(string(module)); !slices.Equal(got, names) {
		t.Errorf("module declares %v, want %v", got, names)
	}

	for _, name := range names {
		c := *FindByName(name)
		c.GoUninstall = func(context.Context, ExecOpts) error {
			t.Fatal("ran imperative uninstaller on NixOS")
			return nil
		}
		result := runComponent(ctx, &c, opts, "nix", false)
		if result.Err != nil || result.Skipped || !result.NeedsRebuild || !result.NixChange.Changed {
			t.Fatalf("uninstall %s = %+v", name, result)
		}
	}
	if names, err := nixos.Declared(cfg); err != nil || len(names) != 0 {
		t.Errorf("uninstalled module declares %v, read error %v", names, err)
	}
}

func TestRunComponentNixOSReusesInstalledPath(t *testing.T) {
	saveTestNixConfig(t)
	c := *FindByName("zsh")
	c.Detect = func() bool { return true }
	calls := 0
	c.GoInstall = func(_ context.Context, opts ExecOpts) error {
		calls++
		if opts.Force {
			t.Error("activated component got asked to reinstall imperatively")
		}
		return nil
	}
	opts := ExecOpts{Force: true, Stdout: io.Discard}
	first := runComponent(context.Background(), &c, opts, "nix", true)
	second := runComponent(context.Background(), &c, opts, "nix", true)
	if calls != 2 || first.Err != nil || first.Skipped || !first.NeedsRebuild ||
		second.Err != nil || second.Skipped || second.NeedsRebuild {
		t.Errorf("install over active component ran config %d times, results %+v and %+v", calls, first, second)
	}
}

func TestRunComponentNixOSSkipsUndeclaredComponent(t *testing.T) {
	saveTestNixConfig(t)
	run := func(context.Context, ExecOpts) error {
		t.Fatal("ran imperative component without a NixOS declaration")
		return nil
	}
	c := Component{Name: "example-tool", GoInstall: run, GoUninstall: run}
	for _, install := range []bool{true, false} {
		result := runComponent(context.Background(), &c, ExecOpts{}, "nix", install)
		if result.Err != nil || !result.Skipped || result.NeedsRebuild {
			t.Errorf("run component without a NixOS declaration = %+v", result)
		}
	}
}

func TestRunComponentNixOSMissingConfigFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	result := runComponent(context.Background(), FindByName("gh"), ExecOpts{}, "nix", true)
	var missing nixos.MissingConfigError
	if result.Skipped || result.NeedsRebuild || !errors.As(result.Err, &missing) {
		t.Errorf("missing config result = %+v", result)
	}
}

func TestNixComponentsDoNotNeedRoot(t *testing.T) {
	names := []string{"gh", "tailscale", "zsh", "ssh"}
	if InstallNeedsRoot("nix", names, true) || InstallNeedsRoot("nix", names, false) {
		t.Error("NixOS install requested root before the rebuild")
	}
	if UninstallNeedsRoot("nix", names) {
		t.Error("NixOS uninstall requested root before the rebuild")
	}
}
