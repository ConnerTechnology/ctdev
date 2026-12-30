package managed

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The origin and user checkout are both temporary, local-only repositories.
func approvedFixture(t *testing.T) (origin, checkout, catalog string) {
	t.Helper()
	dir := t.TempDir()
	// Do not let a test launched from a Git hook address the real checkout.
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_AUTHOR_NAME", "Example")
	t.Setenv("GIT_AUTHOR_EMAIL", "example@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Example")
	t.Setenv("GIT_COMMITTER_EMAIL", "example@example.invalid")
	origin = filepath.Join(dir, "origin")
	checkout = filepath.Join(dir, "local")
	catalog = filepath.Join(checkout, "devices", "catalog.toml")
	runGit(t, dir, "init", "--template=", "--quiet", "-b", "main", origin)
	runGit(t, origin, "config", "uploadpack.allowFilter", "true")
	d := filepath.Join(origin, "devices")
	if err := os.MkdirAll(filepath.Join(d, "profiles"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(d, "catalog.toml"), `profiles_dir = "profiles"
[machines.example]
target = "nixos"
assignment = "vm.toml"
[machines.laptop]
target = "macos"
assignment = "laptop.toml"
`)
	put(t, filepath.Join(d, "vm.toml"), "profiles = [\"common\"]\ncomponents = [\"zsh\"]")
	put(t, filepath.Join(d, "laptop.toml"), `components = ["codex"]`)
	put(t, filepath.Join(d, "profiles", "common.toml"), "components = []")
	put(t, filepath.Join(d, ".gitattributes"), "*.toml export-ignore\n")
	runGit(t, origin, "add", ".")
	runGit(t, origin, "commit", "--quiet", "-m", "initial")
	runGit(t, dir, "clone", "--quiet", "--template=", origin, checkout)
	return origin, checkout, catalog
}

func TestApprovedRemoteOnly(t *testing.T) {
	origin, local, catalog := approvedFixture(t)
	put(t, filepath.Join(origin, "devices", "profiles", "common.toml"), `components = ["gh"]`)
	runGit(t, origin, "commit", "--quiet", "-am", "new profile")
	want := runGit(t, origin, "rev-parse", "HEAD")
	runGit(t, local, "remote", "set-url", "origin", "../origin")
	runGit(t, local, "switch", "-qc", "proposed")
	put(t, catalog, "invalid TOML")
	runGit(t, local, "add", "devices/catalog.toml")
	put(t, catalog, "dirty")
	prev := runGit(t, local, "show-ref")
	index := read(t, filepath.Join(local, ".git", "index"))
	t.Setenv("GIT_DIR", filepath.Join(origin, ".git"))
	t.Setenv("GIT_WORK_TREE", origin)
	got, err := LoadApproved(t.Context(), catalog, "example")
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != want || got.Target != "nixos" || !reflect.DeepEqual(got.Components, []profile.Entry{
		{Name: "gh", Sources: []string{"profile:common"}, RequiredBy: []string{}},
		{Name: "zsh", Sources: []string{"assignment:vm.toml"}, RequiredBy: []string{}},
	}) {
		t.Fatalf("got %+v, want origin/main %s", got, want)
	}
	if rev, err := LatestRevision(t.Context(), catalog); err != nil || rev != want {
		t.Fatalf("latest: %q, %v", rev, err)
	}
	output, err := got.RenderNixOS("example")
	if err != nil || !strings.Contains(output, `users.users."example".shell`) || !strings.Contains(output, "# ctdev-components: gh zsh") {
		t.Fatalf("render: %q, %v", output, err)
	}
	if err := os.Unsetenv("GIT_DIR"); err != nil {
		t.Fatal(err)
	}
	if err := os.Unsetenv("GIT_WORK_TREE"); err != nil {
		t.Fatal(err)
	}
	if runGit(t, local, "show-ref") != prev || read(t, filepath.Join(local, ".git", "index")) != index || read(t, catalog) != "dirty" || runGit(t, local, "branch", "--show-current") != "proposed" {
		t.Fatal("approved read changed checkout")
	}
}

func TestApprovedPreservesDependencies(t *testing.T) {
	_, _, catalog := approvedFixture(t)
	if err := os.Remove(catalog); err != nil {
		t.Fatal(err)
	}
	a, err := LoadApproved(t.Context(), catalog, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if a.Target != "macos" || len(a.Components) != 2 || a.Components[0].Name != "nodenv" || !reflect.DeepEqual(a.Components[0].RequiredBy, []string{"codex"}) {
		t.Fatalf("unexpected dependency graph: %+v", a)
	}
	if s, err := a.RenderNixOS("example"); err == nil || s != "" {
		t.Fatalf("rendered Mac profile: %q, %v", s, err)
	}
}

func TestApprovedRootCatalogAndRecheck(t *testing.T) {
	origin, local, _ := approvedFixture(t)
	put(t, filepath.Join(origin, "catalog.toml"), `profiles_dir = "devices/profiles"
[machines.example]
target = "nixos"
assignment = "devices/vm.toml"
`)
	runGit(t, origin, "config", "uploadpack.allowFilter", "false")
	runGit(t, origin, "add", "catalog.toml")
	runGit(t, origin, "commit", "--quiet", "-m", "root catalog")
	catalog := filepath.Join(local, "catalog.toml")
	got, err := LoadApproved(t.Context(), catalog, "example")
	if err != nil || len(got.Components) != 1 || !reflect.DeepEqual(got.Components[0].Sources, []string{"assignment:devices/vm.toml"}) {
		t.Fatalf("root catalog: %+v, %v", got, err)
	}
	put(t, filepath.Join(origin, "devices", "vm.toml"), `components = ["unknown"]`)
	runGit(t, origin, "commit", "--quiet", "-am", "invalid profile")
	head, err := LatestRevision(t.Context(), catalog)
	if err != nil || head == got.Revision || head != runGit(t, origin, "rev-parse", "HEAD") {
		t.Fatalf("revision recheck = %q, %v", head, err)
	}
	if _, err := LoadApproved(t.Context(), catalog, "example"); err == nil {
		t.Fatal("accepted invalid remote profile")
	}
}

func TestApprovedNoFallback(t *testing.T) {
	origin, local, catalog := approvedFixture(t)
	runGit(t, origin, "branch", "-m", "different")
	if _, err := LoadApproved(t.Context(), catalog, "example"); err == nil {
		t.Fatal("accepted origin without main")
	}
	if _, err := LatestRevision(t.Context(), catalog); err == nil {
		t.Fatal("latest fell back to cached origin/main")
	}
	runGit(t, local, "remote", "set-url", "origin", "../missing-example-value")
	for _, f := range []func() error{
		func() error { _, err := LoadApproved(t.Context(), catalog, "example"); return err },
		func() error { _, err := LatestRevision(t.Context(), catalog); return err },
	} {
		if err := f(); err == nil || strings.Contains(err.Error(), "missing-example-value") {
			t.Fatalf("unclean origin error: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LoadApproved(ctx, catalog, "example"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestApprovedRejectsSymlink(t *testing.T) {
	origin, _, catalog := approvedFixture(t)
	path := filepath.Join(origin, "devices", "vm.toml")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("profiles/common.toml", path); err != nil {
		t.Skip(err)
	}
	runGit(t, origin, "commit", "--quiet", "-am", "replace assignment")
	if _, err := LoadApproved(t.Context(), catalog, "example"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("symlink: %v", err)
	}
}
