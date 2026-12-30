package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
)

func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name+".toml")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveScopes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "shared", `
components = ["gh"]
[macos]
components = ["codex"]
[nixos]
components = ["zsh"]
`)
	write(t, dir, "dev-tools", `components = ["gh"]`)
	base := write(t, dir, "base", `profiles = ["shared", "dev-tools", "shared"]`)
	local := write(t, dir, "local", `
components = ["gh", "gh"]
[macos]
components = ["claude-code", "ccstatusline"]
[nixos]
components = ["zed"]
`)
	gh := Entry{"gh", []string{"assignment:" + local, "profile:dev-tools", "profile:shared"}, []string{}}
	for target, want := range map[string][]Entry{
		"macos": {
			{"nodenv", []string{}, []string{"ccstatusline", "codex"}},
			{"ccstatusline", []string{"assignment:" + local}, []string{"claude-code"}},
			{"claude-code", []string{"assignment:" + local}, []string{}},
			{"codex", []string{"profile:shared"}, []string{}},
			gh,
		},
		"nixos": {
			gh,
			{"zed", []string{"assignment:" + local}, []string{}},
			{"zsh", []string{"profile:shared"}, []string{}},
		},
	} {
		for _, assignments := range [][]string{{base, local}, {local, base, local}} {
			got, err := Resolve(target, dir, assignments)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, Result{target, want}) {
				t.Errorf("%s got %+v, want %+v", target, got, want)
			}
		}
	}
}

func TestEmptyComponents(t *testing.T) {
	path := write(t, t.TempDir(), "local", `components = []`)
	got, err := Resolve("nixos", "", []string{path})
	if err != nil || !reflect.DeepEqual(got, Result{"nixos", []Entry{}}) {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "nested", `profiles = []`)
	write(t, dir, "bad", `unexpected = "text"`)
	for _, tc := range []struct{ input, want string }{
		{`components = [`, "toml:"},
		{`components = 1`, "list"},
		{`components = [false]`, "strings"},
		{`components = ["typo"]`, "unknown component"},
		{`macos.components = ["typo"]`, "unknown component"},
		{`nixos.components = ["rust"]`, "no NixOS declaration"},
		{`components = ["cleanmymac"]`, "unsupported"},
		{`profile = ["shared"]`, "unknown field"},
		{`Components = ["gh"]`, "unknown field"},
		{`macos.profiles = []`, "only components"},
		{`nixos = []`, "only components"},
		{`profiles = ["missing"]`, "missing.toml"},
		{`profiles = ["nested"]`, "cannot reference"},
		{`profiles = ["bad"]`, "unexpected"},
		{`profiles = [""]`, "invalid profile name"},
		{`profiles = ["../outside"]`, "invalid profile name"},
		{`profiles = ["/outside"]`, "invalid profile name"},
		{`profiles = ['..\outside']`, "invalid profile name"},
	} {
		path := write(t, dir, "target", tc.input)
		got, err := Resolve("nixos", dir, []string{path})
		if err == nil || !strings.Contains(err.Error(), tc.want) || got.Components != nil {
			t.Errorf("%s: expected %q, got %+v, err %v", tc.input, tc.want, got, err)
		}
	}
}

func TestRejectProfileSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	outside := write(t, t.TempDir(), "external", `components = ["gh"]`)
	if err := os.Symlink(outside, filepath.Join(dir, "escape.toml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	path := write(t, dir, "target", `profiles = ["escape"]`)
	if _, err := Resolve("nixos", dir, []string{path}); err == nil {
		t.Fatal("resolved profile symlink outside root")
	}
}

func TestRejectIncompleteRequest(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "target", `profiles = ["shared"]`)
	if _, err := Resolve("nixos", "", []string{path}); err == nil {
		t.Fatal("expected profiles directory error")
	}
	if _, err := Resolve("linux", dir, []string{path}); err == nil || !strings.Contains(err.Error(), "target") {
		t.Errorf("expected target error, got %v", err)
	}
	if _, err := Resolve("nixos", dir, nil); err == nil {
		t.Fatal("expected missing assignment error")
	}
}

func TestDependencyFailures(t *testing.T) {
	parent := component.Component{
		Name: "parent", SupportedOS: []component.OS{component.OSAny},
		Dependencies: []string{"child"}, Nix: &nixos.Decl{},
	}
	for _, tc := range []struct {
		child component.Component
		want  string
	}{
		{component.Component{}, "unknown dependency"},
		{component.Component{Name: "child", SupportedOS: []component.OS{component.OSMacOS}}, "unsupported"},
		{component.Component{Name: "child", SupportedOS: []component.OS{component.OSAny}}, "no NixOS declaration"},
		{component.Component{Name: "child", SupportedOS: []component.OS{component.OSAny}, Nix: &nixos.Decl{}, Dependencies: []string{"parent"}}, "cycle"},
	} {
		_, err := expand("nixos", map[string][]string{"parent": {"profile:basic"}}, []component.Component{parent, tc.child})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected %q, got %v", tc.want, err)
		}
	}
}
