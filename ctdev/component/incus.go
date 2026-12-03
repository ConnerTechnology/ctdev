package component

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Incus comes from Zabbly's lts-7.0 repository (github.com/zabbly/incus), not
// the distro's, which is older (Debian 13 ships 6.0). ctdev installs it and
// nothing more: `incus admin init` and membership of incus-admin, which is
// root on the host, are left to whoever sets the machine up.
const (
	incusKeyring    = "/etc/apt/keyrings/zabbly.asc"
	incusSourceFile = "zabbly-incus-lts-7.0.sources"
	incusRepoURL    = "https://pkgs.zabbly.com/incus/lts-7.0"

	// incusKeyFingerprint is "Zabbly Kernel Builds <info@zabbly.com>", as
	// printed in Zabbly's README. testdata/zabbly.asc is a copy of the key
	// pkgs.zabbly.com serves, and TestIncusKeyFingerprintMatchesZabbly fails
	// if the two drift.
	incusKeyFingerprint = "4EFC590696CB15B87C73A3AD82CC8797C838DCFD"
)

var incusKey = pinnedAPTKey{
	Vendor:      "Zabbly",
	URL:         "https://pkgs.zabbly.com/key.asc",
	Fingerprint: incusKeyFingerprint,
	Keyring:     incusKeyring,
}

// incusPackages are what `apt-get install incus` brings in from Zabbly's
// repository: incus depends on incus-base, which depends on incus-client.
var incusPackages = []string{"incus", "incus-base", "incus-client"}

// incusSuites are the releases Zabbly builds lts-7.0 for, and incusArches the
// architectures. A Linux Mint or other Ubuntu derivative uses the Ubuntu
// release it is based on: platform.Detect reads UBUNTU_CODENAME before
// VERSION_CODENAME.
var (
	incusSuites = []string{"jammy", "noble", "resolute", "bookworm", "trixie"}
	incusArches = []string{"amd64", "arm64"}
)

// incusAPTSource is the deb822 entry for Zabbly's lts-7.0 repository, or an
// error when Zabbly has no build for the release or architecture.
func incusAPTSource(codename, arch string) (string, error) {
	if !slices.Contains(incusSuites, codename) {
		return "", fmt.Errorf("zabbly has no Incus 7.0 LTS build for release %q (it builds %s)",
			codename, strings.Join(incusSuites, ", "))
	}
	if !slices.Contains(incusArches, arch) {
		return "", fmt.Errorf("zabbly has no Incus 7.0 LTS build for %s (it builds %s)",
			arch, strings.Join(incusArches, ", "))
	}
	return fmt.Sprintf(`Enabled: yes
Types: deb
URIs: %s
Suites: %s
Components: main
Architectures: %s
Signed-By: %s`, incusRepoURL, codename, arch, incusKeyring), nil
}

// incusInstalled checks for the incus package itself. The incus command alone
// would also match a machine with only incus-client, which has no daemon.
func incusInstalled() bool {
	return sysutil.DebInstalled(context.Background(), "incus")
}

func incusInstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)

	if p.PackageManager != "apt" {
		return unsupportedPMError("incus", p.PackageManager)
	}
	if !opts.Force && alreadyInstalled("incus") {
		fmt.Fprintln(opts.Stdout, "Incus already installed")
		return nil
	}
	source, err := incusAPTSource(p.Codename, p.Arch)
	if err != nil {
		return err
	}

	fmt.Fprintln(opts.Stdout, "Installing Incus...")
	if err := addPinnedAPTKey(ctx, o, incusKey); err != nil {
		return err
	}
	if err := sysutil.AddAPTSource(ctx, o, source, incusSourceFile); err != nil {
		return fmt.Errorf("add incus repo: %w", err)
	}
	if err := sysutil.APTUpdate(ctx, o); err != nil {
		return err
	}
	// btrfs-progs: Zabbly's incus only suggests it, and a btrfs storage pool
	// (the one that enforces a root disk's quota) needs mkfs.btrfs.
	return sysutil.InstallPackage(ctx, o, "incus", "btrfs-progs")
}

// incusUninstall removes the packages and the repository. apt-get remove keeps
// /var/lib/incus, so instances and images survive a reinstall. btrfs-progs
// stays: other filesystems may need it.
func incusUninstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)
	if p.PackageManager != "apt" {
		return unsupportedPMError("incus", p.PackageManager)
	}
	fmt.Fprintln(opts.Stdout, "Removing Incus...")
	if err := sysutil.RemovePackage(ctx, o, incusPackages...); err != nil {
		return err
	}
	return sysutil.RemoveAPTRepo(ctx, o, incusSourceFile, incusKeyring)
}
