package component

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// testdata/google-cloud.gpg is the key Google served on 2026-12-03. It has no
// expiry; a rotation still requires updating the pin and this fixture together.
func TestGcloudKeyFingerprintMatchesGoogle(t *testing.T) {
	requireGPG(t)
	if _, err := verifiedPublicKey(context.Background(), "testdata/google-cloud.gpg", gcloudKeyFingerprint); err != nil {
		t.Fatal(err)
	}
}

// A served key that isn't Google's stops the install before apt trusts it.
func TestGcloudRejectsOtherKey(t *testing.T) {
	requireGPG(t)
	k := gcloudKey
	k.URL = serveKey(t, dockerTestKey(t))
	k.Keyring = filepath.Join(t.TempDir(), "cloud.google.asc")
	err := addPinnedAPTKey(context.Background(), execOpts(ExecOpts{}), k)
	if err == nil || !strings.Contains(err.Error(), "not Google's signing key") {
		t.Fatalf("expected the Google key check to fail, got %v", err)
	}
}

func TestGcloudAPTSource(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			got, err := gcloudAPTSource(arch)
			if err != nil {
				t.Fatal(err)
			}
			want := `Enabled: yes
Types: deb
URIs: https://packages.cloud.google.com/apt
Suites: cloud-sdk
Components: main
Signed-By: /etc/apt/keyrings/cloud.google.asc`
			if got != want {
				t.Errorf("source:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestGcloudAPTSourceRefusesUnservedArchitectures(t *testing.T) {
	for _, arch := range []string{"riscv64", "i386", "armhf", ""} {
		if _, err := gcloudAPTSource(arch); err == nil || !strings.Contains(err.Error(), "Google builds amd64, arm64") {
			t.Errorf("expected an unsupported architecture error for %q, got %v", arch, err)
		}
	}
}
