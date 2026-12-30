//go:build unix

package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/managed"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/checklist"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/spf13/cobra"
)

type updateFixture struct {
	*profileUpdate
	decisions []string
	err       error
}

func updateMachine(t *testing.T) *updateFixture {
	t.Helper()
	managedFixture(t, false)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("NODENV_ROOT", t.TempDir())
	t.Setenv("CTDEV_MANAGED", "catalog.toml")
	t.Setenv("CTDEV_MACHINE", "example")
	oldCheck, oldYes, oldRefresh, oldVersion := flagCheck, flagYes, flagRefreshKeys, version
	version = "dev"
	old := loadProfileUpdate
	t.Cleanup(func() {
		flagCheck, flagYes, flagRefreshKeys, version = oldCheck, oldYes, oldRefresh, oldVersion
		loadProfileUpdate = old
	})
	f := &updateFixture{}
	f.profileUpdate = &profileUpdate{
		Update: &managed.Update{
			Machine: "example", Target: "nixos", Revision: strings.Repeat("a", 40),
			Changes:   []string{"Add gh (profile:tools)", "Remove zed from the managed profile"},
			Protected: []string{"gh", "zed", "zsh", "rex"},
		},
		request: func(context.Context) error {
			f.decisions = append(f.decisions, "request")
			return f.err
		},
		deferUpdate: func() error {
			f.decisions = append(f.decisions, "defer")
			return f.err
		},
	}
	loadProfileUpdate = func(_ context.Context, path, machine string) (*profileUpdate, error) {
		if path != "catalog.toml" || machine != "example" {
			return nil, errors.New("wrong binding")
		}
		return f.profileUpdate, nil
	}
	return f
}

func invokeUpdate(args ...string) (string, error) {
	cmd := &cobra.Command{Use: "update", RunE: runUpdate, SilenceErrors: true, SilenceUsage: true}
	addManagedBinding(cmd)
	cmd.Flags().Bool("profile-only", false, "")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "")
	cmd.Flags().BoolVar(&flagCheck, "check", false, "")
	cmd.Flags().BoolVar(&flagRefreshKeys, "refresh-keys", false, "")
	cmd.Flags().BoolVar(&flagYes, "yes", false, "")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestManagedUpdateDecisions(t *testing.T) {
	f := updateMachine(t)
	if styles.Colored() {
		styles.Disable()
		t.Cleanup(styles.Enable)
	}
	fakeBins(t, map[string]string{"apt": "exit 1"}) // --profile-only must skip every scanner.
	for _, mode := range [][]string{{"--check", "--yes"}, {"--dry-run", "--yes"}, {}} {
		out, err := invokeUpdate(append(mode, "--profile-only")...)
		if err != nil || len(f.decisions) > 0 {
			t.Fatalf("preview %v: decisions %v, err %v", mode, f.decisions, err)
		}
		if strings.Contains(out, "\x1b") {
			t.Fatalf("unexpected escape in preview: %q", out)
		}
		for _, expected := range []string{f.Machine, f.Revision, "Preview only", "1 update available", f.Changes[0], f.Changes[1]} {
			if !strings.Contains(out, expected) {
				t.Errorf("missing %q in %s", expected, out)
			}
		}
	}
	out, err := invokeUpdate("--profile-only", "--yes")
	if err != nil || !slices.Equal(f.decisions, []string{"request"}) || !strings.Contains(out, "pending") {
		t.Fatalf("host request: %q, %v, %v", out, f.decisions, err)
	}
	f.Changes = nil
	out, err = invokeUpdate("--profile-only", "--check")
	if err != nil || !strings.Contains(out, "verified") || len(f.decisions) != 1 {
		t.Fatalf("verified check: %q, %v, %v", out, f.decisions, err)
	}
	if _, err = invokeUpdate("--profile-only", "--yes"); err != nil || len(f.decisions) != 2 {
		t.Fatalf("verified request: %v, %v", f.decisions, err)
	}
}

func TestManagedUpdateGuard(t *testing.T) {
	f := updateMachine(t)
	for _, key := range []string{"CTDEV_MANAGED", "CTDEV_MACHINE"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := invokeUpdate("--profile-only"); err == nil {
		t.Fatal("profile-only accepted a missing managed binding")
	}
	t.Setenv("CTDEV_MANAGED", "")
	if _, err := invokeUpdate("--profile-only"); err == nil {
		t.Fatal("missing catalog fell back to standalone mode")
	}
	t.Setenv("CTDEV_MANAGED", "wrong.toml")
	t.Setenv("CTDEV_MACHINE", "other")
	flags := []string{"--profile-only", "--yes", "--managed", "catalog.toml", "--machine", "example"}
	f.err = errors.New("stale revision")
	if out, err := invokeUpdate(flags...); !errors.Is(err, f.err) || strings.Contains(out, "recorded") {
		t.Fatalf("stale revision: %s, %v", out, err)
	}
	loadProfileUpdate = func(context.Context, string, string) (*profileUpdate, error) {
		return nil, errors.New("origin unavailable")
	}
	if out, err := invokeUpdate("--check"); err == nil || !strings.Contains(err.Error(), "origin unavailable") ||
		strings.Contains(out, "up to date") || len(f.decisions) != 1 {
		t.Fatalf("offline: %s, %v, %v", out, err, f.decisions)
	}
}

func TestManagedUpdateChoice(t *testing.T) {
	f := updateMachine(t)
	ordinary := checklist.UpdateItem{Source: "npm", Name: "example"}
	for _, selected := range [][]checklist.UpdateItem{{ordinary}, {ordinary, profileItem(f.profileUpdate)}} {
		got, err := handleProfileSelection(t.Context(), io.Discard, f.profileUpdate, selected)
		if err != nil || !slices.Equal(got, []checklist.UpdateItem{ordinary}) {
			t.Fatalf("local updates %v, %v", got, err)
		}
	}
	if !slices.Equal(f.decisions, []string{"defer", "request"}) {
		t.Fatalf("decisions %v", f.decisions)
	}
}

func TestManagedUpdateFilters(t *testing.T) {
	f := updateMachine(t)
	withSelfInstallDir(t, "/nix/store/example-ctdev/bin")
	protected := protectedComponents(f.profileUpdate)
	for _, name := range []string{"gh", "zed", "dev.zed.Zed", "oh-my-zsh", "rex-app", "ctdev"} {
		if !protected[name] {
			t.Errorf("unprotected name %q", name)
		}
	}
	if err := os.Mkdir(filepath.Join(os.Getenv("NODENV_ROOT"), ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	fakeBins(t, map[string]string{
		"apt":     `printf '%s\n' 'gh/testing 2 amd64 [upgradable from: 1]' 'example-only/testing 2 amd64 [upgradable from: 1]'`,
		"apt-get": `echo touched > "$HOME/attempted"`,
		"brew":    `[ "$1" = outdated ] || echo touched > "$HOME/attempted"; echo '{"formulae":[],"casks":[]}'`,
		"sudo":    `echo touched > "$HOME/attempted"`,
		"git":     `if [ "$3" = rev-list ]; then echo 0; else echo touched > "$HOME/attempted"; fi`,
	})
	for _, flags := range [][]string{{"--check"}, {"--dry-run"}, {}} {
		out, err := invokeUpdate(append(flags, "--refresh-keys")...)
		if err != nil || !strings.Contains(out, "example-only") || !strings.Contains(out, "Add gh") ||
			strings.Count(out, "gh") != 1 || len(f.decisions) > 0 {
			t.Fatalf("combined preview: %q, %v", out, err)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "attempted")); !os.IsNotExist(err) {
		t.Fatal("preview tried to refresh, fetch, elevate or install")
	}
	fakeBins(t, map[string]string{"flatpak": "exit 1"})
	if out, err := invokeUpdate("--yes"); err == nil || !strings.Contains(out, "Add gh") || len(f.decisions) > 0 {
		t.Fatalf("failed ordinary source: %q, %v", out, err)
	}
}
