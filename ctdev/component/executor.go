package component

import (
	"context"
	"errors"
	"os"
	"os/user"

	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

type ExecResult struct {
	Component string
	Err       error
	Skipped   bool

	NixChange    nixos.Change
	NixConfig    nixos.Config
	NeedsRebuild bool
}

// Install runs a component's installer, mapping ErrUnsupportedOS to a Skipped
// result so unsupported platforms report cleanly instead of as failures.
func Install(ctx context.Context, c *Component, opts ExecOpts) ExecResult {
	return runComponent(ctx, c, opts, platform.Detect().PackageManager, true)
}

// Uninstall runs a component's uninstaller with the same Skipped mapping.
func Uninstall(ctx context.Context, c *Component, opts ExecOpts) ExecResult {
	return runComponent(ctx, c, opts, platform.Detect().PackageManager, false)
}

func runComponent(ctx context.Context, c *Component, opts ExecOpts, pm string, install bool) ExecResult {
	if pm == "nix" {
		return runNixComponent(ctx, c, opts, install)
	}

	result := ExecResult{Component: c.Name}
	fn := c.GoUninstall
	if install {
		fn = c.GoInstall
	}
	result.Err = fn(ctx, opts)
	// Both sentinels mean "not for this platform": ErrUnsupportedOS from
	// component-level branches, ErrUnsupportedPM from sysutil package ops that
	// hit a package manager we don't drive (dnf/pacman).
	if errors.Is(result.Err, ErrUnsupportedOS) || errors.Is(result.Err, sysutil.ErrUnsupportedPM) {
		result.Skipped = true
		result.Err = nil
	}
	return result
}

// runNixComponent edits the module inside the progress run. Cmd uses the
// result to show the diff and offer one privileged rebuild after the TUI exits.
func runNixComponent(ctx context.Context, c *Component, opts ExecOpts, install bool) ExecResult {
	result := ExecResult{Component: c.Name}
	if c.Nix == nil {
		result.Skipped = true
		return result
	}
	cfg, err := nixos.LoadConfig()
	if err != nil {
		result.Err = err
		return result
	}
	name := os.Getenv("USER")
	if name == "" {
		if current, err := user.Current(); err == nil {
			name = current.Username
		}
	}
	change, err := nixos.Apply(execOpts(opts), cfg, c.Name, install, func(name string) *nixos.Decl {
		if name == c.Name {
			return c.Nix
		}
		if other := FindByName(name); other != nil {
			return other.Nix
		}
		return nil
	}, name)
	if err != nil {
		result.Err = err
		return result
	}
	installed := install && c.IsInstalled()
	result.NixChange = change
	result.NixConfig = cfg
	result.NeedsRebuild = change.Changed || (install && !installed)
	if installed {
		// Reuse the installed path for home config, including with --force.
		// Package installation belongs to the declaration above.
		opts.Force = false
		result.Err = c.GoInstall(ctx, opts)
	}
	return result
}
