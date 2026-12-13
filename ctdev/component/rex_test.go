package component

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRexInstall_DryRun(t *testing.T) {
	var out bytes.Buffer
	if err := rexInstall(context.Background(), ExecOpts{DryRun: true, Force: true, Stdout: &out}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	want := []string{"brew install --cask rex-app"}
	if runtime.GOOS == "linux" {
		want = []string{"download " + rexInstallURL, "sh " + os.TempDir()}
		if systemdRunning() {
			want = append(want, "loginctl enable-linger", "rex server install")
		} else {
			want = append(want, "Start one with: rex server start")
		}
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("expected %q in dry-run output; got:\n%s", w, got)
		}
	}
	if strings.Contains(got, "| sh") {
		t.Errorf("install.sh must run from a downloaded file, not a pipe; got:\n%s", got)
	}
}

func TestRexUninstall_DryRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var out bytes.Buffer
	if err := rexUninstall(context.Background(), ExecOpts{DryRun: true, Stdout: &out}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	want := []string{"brew uninstall --cask rex-app"}
	if runtime.GOOS == "linux" {
		want = []string{
			"remove -y rex",
			"rm -f /etc/apt/sources.list.d/rex.sources",
			"rm -f /usr/share/keyrings/rex-archive-keyring.gpg",
			"rm -f /etc/apt/preferences.d/rex",
		}
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("expected %q in dry-run output; got:\n%s", w, got)
		}
	}
	for _, keep := range []string{".config/rex", ".local/state/rex"} {
		if strings.Contains(got, keep) {
			t.Errorf("uninstall must leave %s alone; got:\n%s", keep, got)
		}
	}
}

// Debian's (R)?ex also installs /usr/bin/rex, so a rex on PATH is not enough.
func TestRexInstalledTellsRexFromPerlRex(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux detection asks the rex on PATH; macOS looks for Rex.app")
	}
	for _, tc := range []struct {
		name, script string
		want         bool
	}{
		{"Rex", "#!/bin/sh\necho 'rex 1.0.1'\necho 'commit: 0000000'\n", true},
		{"(R)?ex", "#!/bin/sh\necho \"ERROR - No task named '$1' found.\"\nexit 1\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "rex"), []byte(tc.script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			if got := rexInstalled(); got != tc.want {
				t.Errorf("rexInstalled() = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if rexInstalled() {
			t.Error("rexInstalled() = true with no rex on PATH")
		}
	})
}
