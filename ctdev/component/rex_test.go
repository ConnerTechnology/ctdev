package component

import (
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeSystemd points systemd detection and logind's linger markers at
// temporary directories, so a test takes the same branch on any machine.
func fakeSystemd(t *testing.T, booted, lingeringOn bool) {
	t.Helper()
	oldBooted, oldLinger := systemdBootedDir, lingerDir
	t.Cleanup(func() { systemdBootedDir, lingerDir = oldBooted, oldLinger })
	systemdBootedDir = filepath.Join(t.TempDir(), "missing")
	if booted {
		systemdBootedDir = t.TempDir()
	}
	lingerDir = t.TempDir()
	if lingeringOn {
		u, err := user.Current()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lingerDir, u.Username), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func dryRunRexInstall(t *testing.T, force bool) string {
	t.Helper()
	var out bytes.Buffer
	if err := rexInstall(context.Background(), ExecOpts{DryRun: true, Force: force, Stdout: &out}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return out.String()
}

func TestRexInstall_DryRun(t *testing.T) {
	fakeSystemd(t, true, false)
	got := dryRunRexInstall(t, true)
	want := []string{"brew install --cask rex-app"}
	if runtime.GOOS == "linux" {
		want = []string{"download " + rexInstallURL, "update -qq", "APT_CONFIG=", "sh " + os.TempDir(),
			"loginctl enable-linger", "rex server install"}
		// The update is what waits out a held lists lock, so it has to come
		// before the script's own apt-get update.
		if strings.Index(got, "update -qq") > strings.Index(got, "sh "+os.TempDir()) {
			t.Errorf("apt-get update must run before install.sh; got:\n%s", got)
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

func TestRexInstall_WithoutSystemd(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Rex server setup is Linux only")
	}
	fakeSystemd(t, false, false)
	got := dryRunRexInstall(t, true)
	if !strings.Contains(got, "Start one with: rex server start") {
		t.Errorf("expected the rex server start hint; got:\n%s", got)
	}
	if strings.Contains(got, "loginctl") || strings.Contains(got, "rex server install") {
		t.Errorf("without systemd there is no server to set up; got:\n%s", got)
	}
}

// A rerun over an installed Rex still sets up the server, so it finishes what
// an earlier run left undone. It asks for root only to turn lingering on.
func TestRexInstall_AlreadyInstalledSetsUpServer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Rex server setup is Linux only")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho 'rex 1.0.1'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, tc := range []struct {
		name        string
		lingeringOn bool
	}{
		{"lingering off", false},
		{"lingering on", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeSystemd(t, true, tc.lingeringOn)
			got := dryRunRexInstall(t, false)
			for _, w := range []string{"Rex already installed", "rex server install"} {
				if !strings.Contains(got, w) {
					t.Errorf("expected %q in dry-run output; got:\n%s", w, got)
				}
			}
			if strings.Contains(got, "install.sh") {
				t.Errorf("an installed Rex must not be reinstalled; got:\n%s", got)
			}
			if enables := strings.Contains(got, "loginctl enable-linger"); enables == tc.lingeringOn {
				t.Errorf("enable-linger shown = %v with lingering on = %v; got:\n%s", enables, tc.lingeringOn, got)
			}
			// The sudo password is cached up front only when this says so.
			if needsRoot := InstallNeedsRoot("apt", []string{"rex"}, false); needsRoot == tc.lingeringOn {
				t.Errorf("InstallNeedsRoot = %v with lingering on = %v", needsRoot, tc.lingeringOn)
			}
		})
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
