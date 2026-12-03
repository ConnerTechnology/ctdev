package component

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// testdata/zabbly.asc is the key pkgs.zabbly.com served on 2026-12-02. If
// Zabbly rotates its key (this one expires 2030-08-17), this test says the pin
// is stale.
func TestIncusKeyFingerprintMatchesZabbly(t *testing.T) {
	requireGPG(t)
	if _, err := verifiedPublicKey(context.Background(), "testdata/zabbly.asc", incusKeyFingerprint); err != nil {
		t.Fatal(err)
	}
}

// A served key that isn't Zabbly's stops the install before apt trusts it.
func TestIncusRejectsOtherKey(t *testing.T) {
	requireGPG(t)
	k := incusKey
	k.URL = serveKey(t, dockerTestKey(t))
	k.Keyring = filepath.Join(t.TempDir(), "zabbly.asc")
	err := addPinnedAPTKey(context.Background(), execOpts(ExecOpts{}), k)
	if err == nil || !strings.Contains(err.Error(), "not Zabbly's signing key") {
		t.Fatalf("expected the Zabbly key check to fail, got %v", err)
	}
}

func TestIncusAPTSource(t *testing.T) {
	got, err := incusAPTSource("noble", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	want := `Enabled: yes
Types: deb
URIs: https://pkgs.zabbly.com/incus/lts-7.0
Suites: noble
Components: main
Architectures: amd64
Signed-By: /etc/apt/keyrings/zabbly.asc`
	if got != want {
		t.Errorf("source:\n%s\nwant:\n%s", got, want)
	}
}

// Zabbly builds only some releases. Anything else is refused rather than
// pointed at a suite apt can't fetch.
func TestIncusAPTSourceRefusesUnservedPlatforms(t *testing.T) {
	for _, tc := range []struct{ codename, arch string }{
		{"zena", "amd64"},  // Linux Mint's own codename, never Zabbly's suite
		{"focal", "amd64"}, // an Ubuntu release Zabbly doesn't build
		{"", "amd64"},      // os-release without a codename
		{"trixie", "riscv64"},
	} {
		if _, err := incusAPTSource(tc.codename, tc.arch); err == nil {
			t.Errorf("incusAPTSource(%q, %q) should fail", tc.codename, tc.arch)
		}
	}
}
