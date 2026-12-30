//go:build unix

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
)

func TestUpdatePreservesLegacyFiles(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".local", "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("NODENV_ROOT", t.TempDir())
	fakeBins(t, nil)
	oldCheck, oldDryRun, oldVersion := flagCheck, flagDryRun, version
	flagCheck, flagDryRun, version = false, false, "dev"
	t.Cleanup(func() { flagCheck, flagDryRun, version = oldCheck, oldDryRun, oldVersion })

	// A scan must neither remove the user's files nor execute the retired CLI.
	files := map[string]string{
		filepath.Join(home, ".config", "ctdev", "profiles", "example.toml"): "components = [\"gh\"]\n",
		filepath.Join(state, "ctdev", "applied-profile"):                    "example\n",
		filepath.Join(home, ".local", "bin", "ctops"):                       "#!/bin/sh\necho called >\"$HOME/called\"\n",
	}
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := runUpdate(updateCmd, nil); err != nil {
		t.Fatal(err)
	}
	for path, want := range files {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s changed during update: %q, %v", path, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "called")); !os.IsNotExist(err) {
		t.Fatalf("update probed the retired CLI: %v", err)
	}
}

func TestLegacyCTopsExplicitRemovalOnly(t *testing.T) {
	if component.FindByName("ctops") != nil {
		t.Fatal("retired CLI available for installation")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range []string{"CTDEV_MANAGED", "CTDEV_MACHINE"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	oldDryRun, oldForce, oldBatch := flagDryRun, flagForce, flagBatch
	t.Cleanup(func() { flagDryRun, flagForce, flagBatch = oldDryRun, oldForce, oldBatch })
	dir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ctops")
	if err := os.WriteFile(path, []byte("old executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := managedCommand("", uninstallCmd, "--managed", "missing.toml", "--scope", "machine", "ctops"); err == nil {
		t.Fatal("managed request fell back to standalone uninstall")
	}
	out, err := managedCommand("", uninstallCmd, "--dry-run", "ctops")
	if err != nil || !strings.Contains(out, path) {
		t.Fatalf("dry run = %q, %v", out, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := managedCommand("", uninstallCmd, "ctops"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("old binary remains: %v", err)
	}
	if _, err := managedCommand("", uninstallCmd, "ctops"); err != nil {
		t.Fatalf("repeat removal: %v", err)
	}
	if err := os.Symlink("other-binary", path); err != nil {
		t.Fatal(err)
	}
	if _, err := managedCommand("", uninstallCmd, "--force", "ctops"); err == nil {
		t.Fatal("accepted a symlink instead of the legacy executable")
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "ctops"), []byte("unrelated executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := managedCommand("", uninstallCmd, "ctops"); err == nil {
		t.Fatal("accepted a redirected path outside the home directory")
	}
}
