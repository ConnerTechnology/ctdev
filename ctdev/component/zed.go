package component

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Zed (zed.dev) is a code editor. On macOS it is the `zed` cask, which ctdev
// update offers through brew. On Linux upstream's install.sh puts the stable
// channel under ~/.local, and ctdev update re-runs it when GitHub has a newer
// release. NixOS declares the zed-editor package, whose binary is zeditor.
const (
	zedCask       = "zed"
	zedMacApp     = "/Applications/Zed.app"
	zedInstallURL = "https://zed.dev/install.sh"
)

// zedLinuxPaths lists what install.sh lays down on Linux: the app, its `zed`
// link and the launcher entry. It ignores XDG_DATA_HOME.
func zedLinuxPaths() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return []string{
		filepath.Join(home, ".local", "zed.app"),
		filepath.Join(home, ".local", "bin", "zed"),
		filepath.Join(home, ".local", "share", "applications", "dev.zed.Zed.desktop"),
	}, nil
}

// zedLinuxBin is the CLI inside the app install.sh unpacks.
func zedLinuxBin() (string, error) {
	paths, err := zedLinuxPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths[0], "bin", "zed"), nil
}

func zedInstalled() bool {
	switch runtime.GOOS {
	case "darwin":
		_, err := os.Stat(zedMacApp)
		return err == nil
	case "linux":
		if bin, err := zedLinuxBin(); err == nil {
			if _, err := os.Stat(bin); err == nil {
				return true
			}
		}
		// Never look for `zed` on PATH: ZFS ships an unrelated daemon by that name.
		return sysutil.CommandExists("zeditor")
	}
	return false
}

func zedInstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)

	switch p.OS {
	case platform.MacOS:
	case platform.Linux:
		if p.Arch != "amd64" && p.Arch != "arm64" {
			return fmt.Errorf("no Zed build for Linux %s (requires amd64 or arm64): %w", p.Arch, ErrUnsupportedOS)
		}
	default:
		return ErrUnsupportedOS
	}

	if !opts.Force && alreadyInstalled("zed") {
		fmt.Fprintln(opts.Stdout, "Zed already installed")
		return nil
	}
	fmt.Fprintln(opts.Stdout, "Installing Zed...")

	if p.OS == platform.MacOS {
		return sysutil.BrewCaskInstallVerified(ctx, o, zedCask, zedInstalled)
	}
	return ZedUpdate(ctx, o)
}

// ZedUpdate installs the latest stable Zed on Linux. install.sh replaces an
// existing install in place, so the same run updates it.
func ZedUpdate(ctx context.Context, o sysutil.Opts) error {
	env := []string{
		// Another channel or version in the caller's environment would install
		// something ctdev doesn't track.
		"ZED_CHANNEL=stable",
		"ZED_VERSION=latest",
		// install.sh runs `set -u` and reads SHELL, so where it is unset
		// (containers) it would fail after a good install.
		"SHELL=" + os.Getenv("SHELL"),
	}
	if err := runInstallScript(ctx, o, "Zed", zedInstallURL, "sh", env); err != nil {
		return err
	}
	if o.DryRun {
		return nil
	}
	bin, err := zedLinuxBin()
	if err != nil {
		return err
	}
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("zed installer finished but %s is missing: %w", bin, err)
	}
	return nil
}

// ZedInstalledVersion returns the version of the Zed that install.sh put on
// Linux, or "" when there is none.
func ZedInstalledVersion(ctx context.Context) (string, error) {
	bin, err := zedLinuxBin()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(bin); os.IsNotExist(err) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("zed --version: %w", err)
	}
	// "Zed 1.33.0 <commit>  – /home/x/.local/zed.app/libexec/zed-editor"
	fields := strings.Fields(string(out))
	if len(fields) < 2 || fields[0] != "Zed" {
		return "", fmt.Errorf("could not read zed version from %q", out)
	}
	return fields[1], nil
}

// zedUninstall removes the app. It keeps ~/.config/zed and ~/.local/share/zed,
// the user's settings and database, which is why it doesn't run upstream's
// `zed --uninstall`.
func zedUninstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)
	fmt.Fprintln(opts.Stdout, "Removing Zed...")

	switch p.OS {
	case platform.MacOS:
		return sysutil.BrewCaskRemove(ctx, o, zedCask)
	case platform.Linux:
		paths, err := zedLinuxPaths()
		if err != nil {
			return err
		}
		return sysutil.Run(ctx, o, "rm", append([]string{"-rf"}, paths...)...)
	}
	return ErrUnsupportedOS
}
