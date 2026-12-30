package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runProfile(args ...string) (string, error) {
	cmd := newProfileCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestProfileResolve(t *testing.T) {
	if cmd, _, err := rootCmd.Find([]string{"profile", "resolve"}); err != nil || cmd.Name() != "resolve" {
		t.Fatalf("profile resolve not registered: %v", err)
	}

	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name+".toml")
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("development", "components = [\"gh\"]\n[macos]\ncomponents = [\"codex\"]\n")
	base := write("base", `profiles = ["development"]`)
	local := write("local", `components = ["gh"]`)
	args := []string{"resolve", "--target", "macos", "--profiles-dir", dir, base, local}
	text, err := runProfile(args...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"macos", "gh", "profile:development", "assignment:", "local.toml", "nodenv", "required by codex"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}

	got, err := runProfile(append(args, "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Target     string `json:"target"`
		Components []struct {
			Name       string   `json:"name"`
			Sources    []string `json:"sources"`
			RequiredBy []string `json:"required_by"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatal(err)
	}
	if result.Target != "macos" || len(result.Components) != 3 {
		t.Fatalf("unexpected resolution %s", got)
	}
	for _, entry := range result.Components {
		if entry.Sources == nil || entry.RequiredBy == nil {
			t.Fatalf("expected arrays for sources and required_by: %s", got)
		}
		switch entry.Name {
		case "gh":
			if !slices.Contains(entry.Sources, "assignment:"+local) || !slices.Contains(entry.Sources, "profile:development") {
				t.Errorf("missing gh source: %s", got)
			}
		case "nodenv":
			if !slices.Equal(entry.RequiredBy, []string{"codex"}) {
				t.Errorf("missing nodenv parent: %s", got)
			}
		}
	}
}

func TestProfileResolveRefusesIncompleteRequest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target.toml")
	if err := os.WriteFile(path, []byte(`components = ["gh"]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--profiles-dir", dir, path},
		{"--target", "nixos", path},
		{"--target", "nixos", "--profiles-dir=", path},
		{"--target", "nixos", "--profiles-dir", dir},
		{"--target", "invalid", "--profiles-dir", dir, path},
		{"--target", "nixos", "--profiles-dir", dir, path, filepath.Join(dir, "missing.toml")},
	} {
		got, err := runProfile(append([]string{"resolve", "--json"}, args...)...)
		if err == nil || got != "" {
			t.Errorf("%v: expected error and empty stdout, got %v and %q", args, err, got)
		}
	}
}
