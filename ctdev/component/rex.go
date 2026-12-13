package component

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Rex (https://www.superlogical.com/rex) is Superlogical's terminal and
// session multiplexer. On macOS the rex-app cask installs Rex.app and links
// its rex CLI into Homebrew's bin; ctdev update offers the cask through brew.
// On Linux, Rex's own install.sh adds the Rex apt repository and installs the
// rex package, so apt upgrade keeps it current and it needs no update scanner.
// NixOS gets Rex from its flake, which ctdev doesn't manage.
const (
	rexCask           = "rex-app"
	rexMacApp         = "/Applications/Rex.app"
	rexInstallURL     = "https://pkgs.superlogical.com/rex/install.sh"
	rexSourceFile     = "rex.sources"
	rexPinFile        = "/etc/apt/preferences.d/rex"
	rexKeyring        = "/usr/share/keyrings/rex-archive-keyring.gpg"
	rexKeyringPackage = "rex-archive-keyring"
)

// rexInstalled asks the rex on PATH for its version on Linux rather than
// looking for the command: Debian, Ubuntu and Fedora ship (R)?ex, an
// unrelated Perl tool, as /usr/bin/rex too. Rex prints "rex 1.0.1"; (R)?ex
// has no version task and exits 1.
func rexInstalled() bool {
	switch runtime.GOOS {
	case "darwin":
		_, err := os.Stat(rexMacApp)
		return err == nil
	case "linux":
		// `ctdev info` and `update` run this on every call; don't let a
		// wedged rex hang them.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "rex", "version").Output()
		return err == nil && strings.HasPrefix(string(out), "rex ")
	}
	return false
}

// systemdRunning reports whether systemd booted this machine, the same test
// as sd_booted() and Rex's install.sh. A container can have systemctl
// installed without systemd running, and `rex server install` fails there.
func systemdRunning() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func rexInstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)

	switch p.OS {
	case platform.MacOS:
	case platform.Linux:
		if p.PackageManager != "apt" {
			return unsupportedPMError("Rex", p.PackageManager)
		}
		if p.Arch != "amd64" && p.Arch != "arm64" {
			return fmt.Errorf("no Rex build for Linux %s (requires amd64 or arm64): %w", p.Arch, ErrUnsupportedOS)
		}
	default:
		return ErrUnsupportedOS
	}

	if !opts.Force && alreadyInstalled("rex") {
		fmt.Fprintln(opts.Stdout, "Rex already installed")
		return nil
	}
	fmt.Fprintln(opts.Stdout, "Installing Rex...")

	if p.OS == platform.MacOS {
		return sysutil.BrewCaskInstallVerified(ctx, o, rexCask, rexInstalled)
	}
	if err := rexInstallPackage(ctx, o); err != nil {
		return err
	}
	return rexServerInstall(ctx, o)
}

// rexInstallPackage runs Rex's install.sh as root. The script writes the
// repository, the signing key and a pin that ranks Rex above (R)?ex, checks
// that apt's candidate is Rex, and replaces (R)?ex if it is installed, all of
// which a hand-written apt source would have to repeat. It is downloaded as
// the user and run through SudoRun, not piped into a root shell, so a failed
// download stops here instead of feeding sh nothing.
func rexInstallPackage(ctx context.Context, o sysutil.Opts) error {
	dir, err := os.MkdirTemp("", "ctdev-rex-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "install.sh")
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] download %s → %s\n", rexInstallURL, script)
	} else if err := sysutil.DownloadFile(ctx, rexInstallURL, script); err != nil {
		return err
	}
	if err := sysutil.SudoRun(ctx, o, "sh", script); err != nil {
		return fmt.Errorf("rex installer: %w", err)
	}
	// Detection asks whichever rex comes first on PATH, so check that one: a
	// (R)?ex in /usr/local/bin would leave the package installed but Rex
	// reported missing.
	if !o.DryRun && !rexInstalled() {
		return fmt.Errorf("rex installer finished, but `rex version` on PATH does not report Rex")
	}
	return nil
}

// rexServerInstall sets up the account's own Rex server to start at boot and
// keep running after logout, which is what lets sessions outlive an ssh
// disconnect. `rex server install` runs as the user, not root: the server
// belongs to whoever runs it. Without systemd, Rex's docs say to skip it.
//
// Keeping the server up after logout needs lingering. `rex server install`
// tries to turn it on, but logind lets an account do that for itself only
// through polkit, which minimal servers often lack; there it warns, exits 0,
// and the server stops at logout. So ctdev turns lingering on as root first.
func rexServerInstall(ctx context.Context, o sysutil.Opts) error {
	if !systemdRunning() {
		fmt.Fprintln(o.Stdout, "systemd isn't running here, so nothing starts a Rex server at boot. Start one with: rex server start")
		return nil
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	if err := sysutil.SudoRun(ctx, o, "loginctl", "enable-linger", u.Username); err != nil {
		return err
	}
	return sysutil.Run(ctx, o, "rex", "server", "install")
}

// rexUninstall leaves ~/.config/rex and ~/.local/state/rex, the user's
// settings and saved sessions. It leaves lingering on too, as
// `rex server uninstall` does: other services of the account may need it.
func rexUninstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)
	fmt.Fprintln(opts.Stdout, "Removing Rex...")

	switch p.OS {
	case platform.MacOS:
		return sysutil.BrewCaskRemove(ctx, o, rexCask)
	case platform.Linux:
		if p.PackageManager != "apt" {
			return unsupportedPMError("Rex", p.PackageManager)
		}
		// rex server install enabled Rex's socket for this account. Undoing it
		// stops the server too, and needs rex, so it goes before the package.
		if systemdRunning() && rexInstalled() {
			if err := sysutil.Run(ctx, o, "rex", "server", "uninstall"); err != nil {
				return err
			}
		}
		// The stable channel doesn't publish rex-archive-keyring yet, and
		// apt-get remove fails on a package it can't find, so name it only
		// when it is installed.
		pkgs := []string{"rex"}
		if sysutil.DebInstalled(ctx, rexKeyringPackage) {
			pkgs = append(pkgs, rexKeyringPackage)
		}
		if err := sysutil.APTGet(ctx, o, append([]string{"remove", "-y"}, pkgs...)...); err != nil {
			return err
		}
		if err := sysutil.RemoveAPTRepo(ctx, o, rexSourceFile, rexKeyring); err != nil {
			return err
		}
		return sysutil.SudoRun(ctx, o, "rm", "-f", rexPinFile)
	}
	return ErrUnsupportedOS
}
