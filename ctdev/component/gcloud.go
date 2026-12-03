package component

import (
	"context"
	"fmt"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Google Cloud CLI comes from Homebrew's gcloud-cli cask on macOS and
// Google's cloud-sdk apt repository on Linux. Both bundle gcloud, gsutil and bq.
const (
	gcloudKeyring    = "/etc/apt/keyrings/cloud.google.asc"
	gcloudSourceFile = "google-cloud-cli.sources"

	// gcloudKeyFingerprint is "Artifact Registry Repository Signer
	// <artifact-registry-repository-signer@google.com>", which has no expiry.
	// testdata/google-cloud.gpg is a copy of the key packages.cloud.google.com
	// served on 2026-12-03, and TestGcloudKeyFingerprintMatchesGoogle fails
	// if the two drift.
	gcloudKeyFingerprint = "35BAA0B33E9EB396F59CA838C0BA5CE6DC6315A3"
)

var gcloudKey = pinnedAPTKey{
	Vendor:      "Google",
	URL:         "https://packages.cloud.google.com/apt/doc/apt-key.gpg",
	Fingerprint: gcloudKeyFingerprint,
	Keyring:     gcloudKeyring,
}

// gcloudAPTSource uses Google's fixed cloud-sdk suite on every distro, and
// refuses architectures without a Google Cloud CLI build before apt runs.
func gcloudAPTSource(arch string) (string, error) {
	if arch != "amd64" && arch != "arm64" {
		return "", fmt.Errorf("no Google Cloud CLI build for %s (Google builds amd64, arm64)", arch)
	}
	return fmt.Sprintf(`Enabled: yes
Types: deb
URIs: https://packages.cloud.google.com/apt
Suites: cloud-sdk
Components: main
Signed-By: %s`, gcloudKeyring), nil
}

func gcloudInstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)
	if !opts.Force && alreadyInstalled("gcloud") {
		fmt.Fprintln(opts.Stdout, "gcloud already installed")
		return nil
	}

	fmt.Fprintln(opts.Stdout, "Installing gcloud...")
	switch p.PackageManager {
	case "brew":
		return sysutil.BrewCaskInstallVerified(ctx, o, "gcloud-cli",
			func() bool { return sysutil.CommandExists("gcloud") })
	case "apt":
		source, err := gcloudAPTSource(p.Arch)
		if err != nil {
			return err
		}
		if err := addPinnedAPTKey(ctx, o, gcloudKey); err != nil {
			return err
		}
		if err := sysutil.AddAPTSource(ctx, o, source, gcloudSourceFile); err != nil {
			return fmt.Errorf("add gcloud repo: %w", err)
		}
		if err := sysutil.APTUpdate(ctx, o); err != nil {
			return err
		}
		return sysutil.InstallPackage(ctx, o, "google-cloud-cli")
	default:
		return unsupportedPMError("gcloud", p.PackageManager)
	}
}

func gcloudUninstall(ctx context.Context, opts ExecOpts) error {
	p := platform.Detect()
	o := execOpts(opts)
	fmt.Fprintln(opts.Stdout, "Removing gcloud...")
	switch p.PackageManager {
	case "brew":
		return sysutil.BrewCaskRemove(ctx, o, "gcloud-cli")
	case "apt":
		if err := sysutil.RemovePackage(ctx, o, "google-cloud-cli"); err != nil {
			return err
		}
		return sysutil.RemoveAPTRepo(ctx, o, gcloudSourceFile, gcloudKeyring)
	default:
		return unsupportedPMError("gcloud", p.PackageManager)
	}
}
