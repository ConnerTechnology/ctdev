package component

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// execOpts converts component ExecOpts to sysutil Opts.
func execOpts(opts ExecOpts) sysutil.Opts {
	return sysutil.Opts{Stdout: opts.Stdout, DryRun: opts.DryRun, NoSudoPrompt: opts.NoSudoPrompt}
}

// unsupportedPMError wraps ErrUnsupportedOS with a descriptive message so the
// executor's errors.Is(err, ErrUnsupportedOS) check maps it to Skipped.
// Use this in the default branch of package-manager switches.
func unsupportedPMError(component, pm string) error {
	return fmt.Errorf("%s install not supported for package manager %q: %w", component, pm, ErrUnsupportedOS)
}

// componentByName is populated from Registry in init(). Indexing it from
// within installer functions avoids the init-time cycle that would otherwise
// arise from `slackInstall -> alreadyInstalled -> FindByName -> Registry`.
var componentByName = make(map[string]*Component)

func init() {
	for i := range Registry {
		componentByName[Registry[i].Name] = &Registry[i]
	}
}

// alreadyInstalled is the canonical install-time "is this already present?"
// check. It delegates to the registry entry's IsInstalled so detection logic
// (Detect, DetectApps, DetectCmd, DetectPath) lives in exactly one place rather than
// being duplicated inline in each installer.
func alreadyInstalled(name string) bool {
	c := componentByName[name]
	return c != nil && c.IsInstalled()
}

// installDebWithDepFix installs a downloaded .deb with `apt-get install`,
// which pulls in its dependencies in the same step and goes through
// sysutil.APTGet's lock wait, unlike `dpkg -i`. apt-get takes a file only when
// the argument looks like a path, so debPath is made absolute. It then
// verifies pkgName is actually installed rather than trusting the exit code.
func installDebWithDepFix(ctx context.Context, o sysutil.Opts, debPath, pkgName string) error {
	abs, err := filepath.Abs(debPath)
	if err != nil {
		return err
	}
	if err := sysutil.APTGet(ctx, o, "install", "-y", abs); err != nil {
		return err
	}
	// Dry-run can't verify; trust the call chain.
	if o.DryRun {
		return nil
	}
	if !sysutil.IsPackageInstalled(pkgName) {
		return fmt.Errorf("%s not reported installed after installing %s", pkgName, abs)
	}
	return nil
}

func SimplePackageInstaller(name string) func(context.Context, ExecOpts) error {
	return func(ctx context.Context, opts ExecOpts) error {
		o := execOpts(opts)
		if !opts.Force && sysutil.CommandExists(name) {
			fmt.Fprintf(opts.Stdout, "%s already installed\n", name)
			return nil
		}
		fmt.Fprintf(opts.Stdout, "Installing %s...\n", name)
		return sysutil.InstallPackage(ctx, o, name)
	}
}

func SimplePackageUninstaller(name string) func(context.Context, ExecOpts) error {
	return func(ctx context.Context, opts ExecOpts) error {
		o := execOpts(opts)
		fmt.Fprintf(opts.Stdout, "Removing %s...\n", name)
		return sysutil.RemovePackage(ctx, o, name)
	}
}

// SimpleCaskInstaller and SimpleCaskUninstaller are for a macOS-only component
// named after its Homebrew cask.
func SimpleCaskInstaller(name string) func(context.Context, ExecOpts) error {
	return func(ctx context.Context, opts ExecOpts) error {
		if platform.Detect().OS != platform.MacOS {
			return ErrUnsupportedOS
		}
		o := execOpts(opts)
		if !opts.Force && alreadyInstalled(name) {
			fmt.Fprintf(opts.Stdout, "%s already installed\n", name)
			return nil
		}
		fmt.Fprintf(opts.Stdout, "Installing %s...\n", name)
		return sysutil.BrewCaskInstallVerified(ctx, o, name,
			func() bool { return alreadyInstalled(name) })
	}
}

func SimpleCaskUninstaller(name string) func(context.Context, ExecOpts) error {
	return func(ctx context.Context, opts ExecOpts) error {
		if platform.Detect().OS != platform.MacOS {
			return ErrUnsupportedOS
		}
		o := execOpts(opts)
		fmt.Fprintf(opts.Stdout, "Removing %s...\n", name)
		return sysutil.BrewCaskRemove(ctx, o, name)
	}
}

// runInstallScript downloads a vendor's install script from url and runs it
// with shell, adding env to its environment. name is the vendor's, for errors.
func runInstallScript(ctx context.Context, o sysutil.Opts, name, url, shell string, env []string) error {
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] download and run %s\n", url)
		return nil
	}
	// Finish the download before running any of it. Even a failed transfer
	// can leave a prefix that the shell would interpret as a valid program, and
	// a failed download must not look like a successful update.
	dir, err := os.MkdirTemp("", "ctdev-install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "install.sh")
	if err := sysutil.Run(ctx, o, "curl", "-fsSL", "-o", script, url); err != nil {
		return fmt.Errorf("download %s installer: %w", name, err)
	}
	if err := sysutil.RunEnv(ctx, o, env, shell, script); err != nil {
		return fmt.Errorf("run %s installer: %w", name, err)
	}
	return nil
}

// deployOrDryRun deploys an embedded config file, or reports it under --dry-run.
func deployOrDryRun(o sysutil.Opts, srcEmbed, dst string) error {
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] deploy %s → %s\n", filepath.Base(srcEmbed), dst)
		return nil
	}
	return sysutil.DeployFileFromFS(Configs, srcEmbed, dst)
}

// pinnedAPTKey is a vendor's apt signing key, trusted by fingerprint rather
// than by where it was downloaded from.
type pinnedAPTKey struct {
	Vendor      string // names the vendor when a served key isn't the pinned one
	URL         string
	Fingerprint string // 40 hex digits, no spaces
	Keyring     string // under /etc/apt/keyrings, named by the source's Signed-By
}

// addPinnedAPTKey downloads k and installs it only if it is the key the vendor
// signs its packages with. What gets installed is gpg's re-export of that one
// public key, never the downloaded bytes, so nothing else a tampered download
// carried can reach the keyring. It goes in ASCII-armored: apt reads an
// armored .asc named by signed-by.
func addPinnedAPTKey(ctx context.Context, o sysutil.Opts, k pinnedAPTKey) error {
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] download %s, check fingerprint %s → %s\n", k.URL, k.Fingerprint, k.Keyring)
		return nil
	}
	if err := sysutil.EnsureGPG(ctx, o); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "apt-key-*.asc")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.Close()

	if err := sysutil.DownloadFile(ctx, k.URL, tmp.Name()); err != nil {
		return fmt.Errorf("download %s apt key: %w", k.Vendor, err)
	}
	key, err := verifiedPublicKey(ctx, tmp.Name(), k.Fingerprint)
	if err != nil {
		return fmt.Errorf("%s apt key from %s is not %s's signing key, not installing: %w", k.Vendor, k.URL, k.Vendor, err)
	}
	if err := sysutil.SudoRun(ctx, o, "install", "-m", "0755", "-d", filepath.Dir(k.Keyring)); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(k.Keyring), err)
	}
	return sysutil.SudoWriteFileMode(ctx, o, string(key), k.Keyring, "0644")
}

// verifiedPublicKey returns the armored public key in keyPath, provided the
// file holds exactly one OpenPGP primary key, its fingerprint is want (40 hex
// digits, no spaces) and nothing in it is secret key material. Exactly one,
// not "at least one": a keyring file is trusted whole, so a second key riding
// along with the vendor's would be trusted too, and apt's sqv accepts
// signatures from a secret key in a signed-by file.
//
// The bytes returned are gpg's re-export of the pinned key, not the file
// itself, so whatever else the file carried never reaches the caller. gpg runs
// in a throwaway home; the user's own keyring is never read or touched.
func verifiedPublicKey(ctx context.Context, keyPath, want string) ([]byte, error) {
	home, err := os.MkdirTemp("", "ctdev-gnupg-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)

	out, err := runGPG(ctx, home, "--show-keys", "--with-colons", keyPath)
	if err != nil {
		return nil, fmt.Errorf("read OpenPGP key %s: %w", keyPath, err)
	}
	got, err := primaryKeyFingerprints(string(out))
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", keyPath, err)
	case len(got) == 0:
		return nil, fmt.Errorf("no OpenPGP key in %s, want %s", keyPath, want)
	case len(got) != 1 || got[0] != want:
		return nil, fmt.Errorf("key fingerprint is %s, want %s", strings.Join(got, ", "), want)
	}

	if _, err := runGPG(ctx, home, "--import", keyPath); err != nil {
		return nil, fmt.Errorf("import OpenPGP key %s: %w", keyPath, err)
	}
	key, err := runGPG(ctx, home, "--export", "--armor", want)
	if err != nil {
		return nil, fmt.Errorf("export OpenPGP key %s: %w", want, err)
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("export OpenPGP key %s: gpg exported nothing", want)
	}
	return key, nil
}

// runGPG runs gpg against home and returns its stdout. On failure the error
// carries gpg's stderr, which is where it says what was wrong with the key.
func runGPG(ctx context.Context, home string, args ...string) ([]byte, error) {
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, "gpg", append([]string{"--homedir", home, "--batch"}, args...)...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gpg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// primaryKeyFingerprints picks the primary keys' fingerprints out of gpg
// --with-colons output. Each primary record is followed by its "fpr"; the
// "fpr" records after a "sub" belong to subkeys and are skipped. Any secret
// key or subkey ("sec", "ssb") is an error: a vendor's public key file never
// has one.
func primaryKeyFingerprints(colons string) ([]string, error) {
	var fprs []string
	afterPrimary := false
	for _, line := range strings.Split(colons, "\n") {
		fields := strings.Split(line, ":")
		switch fields[0] {
		case "sec", "ssb":
			return nil, fmt.Errorf("contains secret key material (%s record)", fields[0])
		case "pub":
			afterPrimary = true
		case "sub":
			afterPrimary = false
		case "fpr":
			if afterPrimary && len(fields) > 9 {
				fprs = append(fprs, fields[9])
				afterPrimary = false
			}
		}
	}
	return fprs, nil
}

// ensureGitClone clones a repo if the destination doesn't exist, or pulls if it does.
func ensureGitClone(ctx context.Context, o sysutil.Opts, url, dest string) error {
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] git clone %s %s\n", url, dest)
		return nil
	}

	if dirExists(dest) {
		return sysutil.Run(ctx, o, "git", "-C", dest, "pull", "--ff-only")
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return sysutil.Run(ctx, o, "git", "clone", url, dest)
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
