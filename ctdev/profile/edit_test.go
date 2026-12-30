package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEditComponents(t *testing.T) {
	for _, tc := range []struct {
		input, table string
		add          bool
		want         string
	}{
		{"", "", true, "components = [\"gh\"]\n"},
		{"components = ['zed', 'gh', 'zed']", "", false, "components = [\"zed\"]"},
		{"# Base\nprofiles = ['tools']\n[nixos]\ncomponents = []\n", "", true,
			"components = [\"gh\"]\n# Base\nprofiles = ['tools']\n[nixos]\ncomponents = []\n"},
		{"profiles = []\r\ncomponents = []", "macos", true,
			"profiles = []\r\ncomponents = []\r\n[macos]\r\ncomponents = [\"gh\"]\r\n"},
		{"components  = [\n  'zsh',\n]  # keep\n[nixos]\ncomponents = []", "", true,
			"components  = [\"zsh\", \"gh\"]  # keep\n[nixos]\ncomponents = []"},
		{"[macos]\ncomponents = ['gh']\n[nixos]\ncomponents = ['gh']", "macos", false,
			"[macos]\ncomponents = []\n[nixos]\ncomponents = ['gh']"},
		{"'nixos'.'components'=['gh', 'zsh', 'gh']", "nixos", false, "'nixos'.'components'=[\"zsh\"]"},
		{"macos = {components = ['zed']} # keep", "macos", true, "macos = {components = [\"zed\", \"gh\"]} # keep"},
	} {
		input := []byte(tc.input)
		got, err := EditComponents(input, tc.table, []string{"gh", "gh"}, tc.add)
		if err != nil || string(got) != tc.want || string(input) != tc.input {
			t.Errorf("edit %q in %q = %q, %v, want %q; input now %q", tc.table, tc.input, got, err, tc.want, input)
		}
		again, err := EditComponents(got, tc.table, []string{"gh"}, tc.add)
		if err != nil || !bytes.Equal(got, again) {
			t.Errorf("retry produced %q, %v, want %q", again, err, got)
		}
	}
}

func TestReferences(t *testing.T) {
	names, err := References([]byte(`profiles = ["dev", "tools"]`))
	if err != nil || !reflect.DeepEqual(names, []string{"dev", "tools"}) {
		t.Fatalf("References = %v, %v", names, err)
	}
	if names, err := References([]byte(`profiles = ["dev", "../tmp"]`)); err == nil || names != nil {
		t.Fatalf("References accepted invalid input: %v, %v", names, err)
	}
}

func TestEditComponentsPreservesNoOps(t *testing.T) {
	input := []byte("components=[\n  'gh', # keep\n]\n")
	for _, add := range []bool{false, true} {
		name := "zed"
		if add {
			name = "gh"
		}
		got, err := EditComponents(input, "", []string{name}, add)
		if err != nil || !bytes.Equal(got, input) {
			t.Fatalf("edit produced %q, %v, want no change", got, err)
		}
	}
}

func TestEditComponentsRejectsUnsafeChanges(t *testing.T) {
	for _, tc := range []struct{ text, table, name string }{
		{`components = [`, "", "gh"},
		{`components = 1`, "", "gh"},
		{`components = []`, "linux", "gh"},
		{`components = ["gh"]`, "", "typo"},
		{`profiles = ["../"]`, "nixos", "gh"},
		{`macos.settings = 1`, "", "gh"},
		{"[macos]\ncomponents = [\n # comment\n]", "macos", "gh"},
	} {
		if got, err := EditComponents([]byte(tc.text), tc.table, []string{tc.name}, true); err == nil || got != nil {
			t.Errorf("edit %q, %q, %q = %q, %v, expected failure", tc.text, tc.table, tc.name, got, err)
		}
	}
}

func TestResolveWith(t *testing.T) {
	dir := t.TempDir()
	profile := write(t, dir, "shared", `components = ["zed"]`)
	base := write(t, dir, "base", `profiles = ["shared"]`)
	local := write(t, dir, "local", `components = []`)
	files := []string{base, local}
	before, err := Resolve("nixos", dir, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want []Entry
	}{
		{profile, []Entry{{"gh", []string{"profile:shared"}, []string{}}}},
		{local, []Entry{{"gh", []string{"assignment:" + local}, []string{}}, {"zed", []string{"profile:shared"}, []string{}}}},
		{filepath.Join(dir, "other.toml"), before.Components},
	} {
		relative, err := filepath.Rel(dir, tc.path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ResolveWith("nixos", dir, files, dir+"/./"+relative, []byte(`components = ["gh"]`))
		if err != nil || !reflect.DeepEqual(got.Components, tc.want) {
			t.Errorf("override %q: %+v %v, want %+v", tc.path, got, err, tc.want)
		}
	}
	if got, err := ResolveWith("nixos", dir, files, profile, []byte(`components = ["rust"]`)); err == nil || got.Components != nil {
		t.Errorf("invalid preview = %+v, %v", got, err)
	}
	if after, err := Resolve("nixos", dir, files); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("on-disk results changed: %+v, %v", after, err)
	}
	missing := filepath.Join(dir, "new.toml")
	if _, err := ResolveWith("macos", dir, []string{missing}, missing, []byte(`components = ["gh"]`)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("preview created an assignment")
	}
}
