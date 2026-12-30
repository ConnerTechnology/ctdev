package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
)

func TestProfileRender(t *testing.T) {
	t.Setenv("USER", "other-login")
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name+".toml")
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("development", "components = [\"gh\"]\n[macos]\ncomponents = [\"zed\"]\n")
	base := write("base", `profiles = ["development"]`)
	local := write("local", `components = ["zsh", "gh"]`)
	// The command must emit exactly the renderer's bytes, with no banners.
	want, err := profile.RenderNixOS(dir, []string{base, local}, "example-user")
	if err != nil || want == "" {
		t.Fatalf("render fixture: %q, %v", want, err)
	}
	for _, paths := range [][]string{{base, local}, {local, base}} {
		args := []string{"render", "--target", "nixos", "--user", "example-user", "--profiles-dir", dir}
		got, err := runProfile(append(args, paths...)...)
		if err != nil || got != want {
			t.Fatalf("profile render: err %v, stdout %q, want %q", err, got, want)
		}
	}
}

func TestProfileRenderRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "valid.toml")
	if err := os.WriteFile(path, []byte(`components = ["gh"]`), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "module.nix")
	for _, args := range [][]string{
		{"--user", "example", "--profiles-dir", dir, path},
		{"--target", "macos", "--user", "example", "--profiles-dir", dir, path},
		{"--target", "nixos", "--profiles-dir", dir, path},
		{"--target", "nixos", "--user=", "--profiles-dir", dir, path},
		{"--target", "nixos", "--user", "example.invalid", "--profiles-dir", dir, path},
		{"--target", "nixos", "--user", "example", path},
		{"--target", "nixos", "--user", "example", "--profiles-dir=", path},
		{"--target", "nixos", "--user", "example", "--profiles-dir", dir},
		{"--target", "nixos", "--user", "example", "--profiles-dir", dir, path, filepath.Join(dir, "missing.toml")},
		{"--target", "nixos", "--user", "example", "--profiles-dir", dir, "--output", output, path},
	} {
		got, err := runProfile(append([]string{"render"}, args...)...)
		if err == nil || got != "" {
			t.Errorf("%v: expected error and empty stdout, got %v and %q", args, err, got)
		}
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("unexpected output path %s: %v", output, err)
	}
}
