//go:build unix

package component

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func writeZedTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestZedUpdate(t *testing.T) {
	tools := map[string]string{}
	for _, name := range []string{"sh", "mkdir"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		tools[name] = path
	}
	const install = `mkdir -p "$HOME/.local/zed.app/bin"; printf '%s' "$ZED_CHANNEL $ZED_VERSION ${SHELL-unset}" > "$HOME/.local/zed.app/bin/zed"`
	for _, tt := range []struct {
		name, script string
		curlExit     string
		existing, ok bool
		want         string
	}{
		{name: "installs the latest stable, whatever the environment asks for", script: install, curlExit: "0", ok: true, want: "stable latest "},
		{name: "failed download over an older install", script: install, curlExit: "22", existing: true, want: "old"},
		{name: "installer leaves nothing", script: "exit 0", curlExit: "0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bin, home := t.TempDir(), t.TempDir()
			t.Setenv("PATH", bin)
			t.Setenv("HOME", home)
			t.Setenv("ZED_CHANNEL", "preview")
			t.Setenv("ZED_VERSION", "0.1.0")
			t.Setenv("SHELL", "")
			os.Unsetenv("SHELL")
			for name, path := range tools {
				if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			// Stands in for `curl -fsSL -o <file> <url>`.
			writeZedTestFile(t, filepath.Join(bin, "curl"),
				"#!/bin/sh\nprintf '%s\\n' \"$ZED_TEST_SCRIPT\" > \"$3\"\nexit "+tt.curlExit+"\n")
			t.Setenv("ZED_TEST_SCRIPT", tt.script)
			app := filepath.Join(home, ".local", "zed.app", "bin", "zed")
			if tt.existing {
				writeZedTestFile(t, app, "old")
			}

			err := ZedUpdate(context.Background(), execOpts(ExecOpts{Stdout: io.Discard}))
			if (err == nil) != tt.ok {
				t.Errorf("ZedUpdate() = %v, want success %t", err, tt.ok)
			}
			if got, _ := os.ReadFile(app); string(got) != tt.want {
				t.Errorf("installed zed = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestZedDetectionIgnoresZFSDaemon(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("macOS detects the app bundle")
	}
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin)
	writeZedTestFile(t, filepath.Join(bin, "zed"), "#!/bin/sh\n")
	if FindByName("zed").IsInstalled() {
		t.Error("a `zed` on PATH counted as the editor")
	}
	writeZedTestFile(t, filepath.Join(bin, "zeditor"), "#!/bin/sh\n")
	if !FindByName("zed").IsInstalled() {
		t.Error("nixpkgs' zeditor was not detected")
	}
}

func TestZedInstalledVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, err := ZedInstalledVersion(context.Background()); got != "" || err != nil {
		t.Errorf("with no install = %q, %v", got, err)
	}
	app := filepath.Join(home, ".local", "zed.app", "bin", "zed")
	writeZedTestFile(t, app, "#!/bin/sh\necho 'Zed 1.33.0 0123abc  – /example/libexec/zed-editor'\n")
	if got, err := ZedInstalledVersion(context.Background()); got != "1.33.0" || err != nil {
		t.Errorf("version = %q, %v, want 1.33.0", got, err)
	}
	writeZedTestFile(t, app, "#!/bin/sh\necho garbage\n")
	if got, err := ZedInstalledVersion(context.Background()); err == nil {
		t.Errorf("unreadable version = %q, want an error", got)
	}
}

func TestZedUninstallKeepsUserData(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("macOS removes the cask")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	removed := []string{".local/zed.app/bin/zed", ".local/bin/zed", ".local/share/applications/dev.zed.Zed.desktop"}
	kept := []string{".config/zed/settings.json", ".local/share/zed/db/example"}
	for _, p := range append(append([]string{}, removed...), kept...) {
		writeZedTestFile(t, filepath.Join(home, p), "example")
	}
	if err := zedUninstall(context.Background(), ExecOpts{Stdout: io.Discard}); err != nil {
		t.Fatal(err)
	}
	for _, p := range removed {
		if _, err := os.Lstat(filepath.Join(home, p)); !os.IsNotExist(err) {
			t.Errorf("%s was not removed: %v", p, err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(filepath.Join(home, p)); err != nil {
			t.Errorf("%s was not kept: %v", p, err)
		}
	}
}
