package platform

import (
	"runtime"
	"testing"
)

func TestDetectOS(t *testing.T) {
	info := Detect()
	if runtime.GOOS == "linux" {
		if info.OS != Linux {
			t.Errorf("expected Linux, got %s", info.OS)
		}
		if info.PackageManager == "" {
			t.Error("expected package manager to be detected")
		}
	} else if runtime.GOOS == "darwin" {
		if info.OS != MacOS {
			t.Errorf("expected MacOS, got %s", info.OS)
		}
		if info.PackageManager != "brew" {
			t.Errorf("expected brew, got %s", info.PackageManager)
		}
	}
	if info.Arch == "" {
		t.Error("expected arch to be detected")
	}
}

func TestParseOSReleaseCodename(t *testing.T) {
	for _, tc := range []struct {
		name, osRelease, wantID, wantCodename string
	}{
		{"Linux Mint uses its Ubuntu base", "ID=linuxmint\nVERSION_ID=\"22.3\"\nVERSION_CODENAME=zena\nUBUNTU_CODENAME=noble\n", "linuxmint", "noble"},
		{"Ubuntu", "ID=ubuntu\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\nUBUNTU_CODENAME=noble\n", "ubuntu", "noble"},
		{"Debian has no Ubuntu codename", "ID=debian\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\n", "debian", "trixie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, _, codename := parseOSRelease(tc.osRelease)
			if id != tc.wantID || codename != tc.wantCodename {
				t.Errorf("got ID %q codename %q, want %q %q", id, codename, tc.wantID, tc.wantCodename)
			}
		})
	}
}

func TestDetectPackageManagerFromOSRelease(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name, osRelease, want string
		os                    OS
	}{
		{"NixOS", "ID=\"nixos\"\n", "nix", Linux},
		{"Debian with no package manager on PATH", "ID=debian\n", "unknown", Linux},
		{"macOS", "", "brew", MacOS},
		{"Windows", "ID=nixos\n", "", Windows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, _, _ := parseOSRelease(tc.osRelease)
			if got := detectPackageManager(tc.os, id); got != tc.want {
				t.Errorf("package manager for %s/%s = %q, want %q", tc.os, id, got, tc.want)
			}
		})
	}
}
