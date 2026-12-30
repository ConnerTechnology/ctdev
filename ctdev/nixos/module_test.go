package nixos

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

func testDecl(name string) *Decl {
	switch name {
	case "gh":
		return &Decl{Packages: []string{"gh"}}
	case "tailscale":
		return &Decl{Settings: []string{"services.tailscale.enable = true;"}}
	case "zsh":
		return &Decl{Settings: []string{"programs.zsh.enable = true;", "users.users.{user}.shell = lib.mkDefault pkgs.zsh;"}}
	default:
		return nil
	}
}

func TestRenderAndParse(t *testing.T) {
	const want = `# Managed by ctdev. Do not edit by hand: ` + "`ctdev install` and `ctdev uninstall`" + ` rewrite this file.
# ctdev-components: gh tailscale zsh
{ pkgs, lib, ... }:
{
  environment.systemPackages = with pkgs; [
    gh
  ];
  services.tailscale.enable = true;
  programs.zsh.enable = true;
  users.users.example-user.shell = lib.mkDefault pkgs.zsh;
}
`
	names := []string{"gh", "tailscale", "zsh"}
	for _, order := range [][]string{names, {"zsh", "gh", "tailscale", "gh"}} {
		module, err := Render(order, testDecl, "example-user")
		if err != nil {
			t.Fatal(err)
		}
		if module != want {
			t.Errorf("Render(%v) =\n%s\nwant:\n%s", order, module, want)
		}
		if parsed := Parse(module); !slices.Equal(parsed, names) {
			t.Errorf("Parse(Render(%v)) = %v, want %v", order, parsed, names)
		}
	}
	if got := Parse("environment.systemPackages = with pkgs; [ gh ];\n"); len(got) != 0 {
		t.Errorf("Parse read outside the marker: %v", got)
	}
}

func TestRenderRejectsUnsafeLoginName(t *testing.T) {
	if _, err := Render([]string{"zsh"}, testDecl, "example.user"); err == nil {
		t.Fatal("Render accepted a login name containing a Nix attribute separator")
	}
}

func TestApplyAddAndRemove(t *testing.T) {
	cfg := Config{Flake: t.TempDir(), Host: "example-host", Module: "hosts/example-host/ctdev.nix"}
	o := sysutil.Opts{}
	path := filepath.Join(cfg.Flake, cfg.Module)

	first, err := Apply(o, cfg, "gh", true, testDecl, "example-user")
	if err != nil || !first.Changed || first.Path != path || !strings.Contains(first.Diff, "+     gh") {
		t.Fatalf("first Apply = %+v, %v", first, err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Apply(o, cfg, "gh", true, testDecl, "example-user")
	if err != nil || second.Changed || second.Diff != "" {
		t.Fatalf("second Apply = %+v, %v", second, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("unchanged module = %q, %v, want %q", after, err, before)
	}

	// Regeneration drops edits to the derived body even if the marker matches.
	if err := os.WriteFile(path, append(after, []byte("# hand edit\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	drift, err := Apply(o, cfg, "gh", true, testDecl, "example-user")
	if err != nil || !drift.Changed || !strings.Contains(drift.Diff, "- # hand edit") {
		t.Fatalf("Apply over edited body = %+v, %v", drift, err)
	}
	removed, err := Apply(o, cfg, "gh", false, testDecl, "example-user")
	if err != nil || !removed.Changed || !strings.Contains(removed.Diff, "-     gh") {
		t.Fatalf("remove Apply = %+v, %v", removed, err)
	}
	empty, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Render(nil, testDecl, "example-user")
	if err != nil || string(empty) != want || strings.Contains(string(empty), "environment.systemPackages") {
		t.Fatalf("empty module = %q, want %q (Render error %v)", empty, want, err)
	}
}

func TestApplyDryRun(t *testing.T) {
	cfg := Config{Flake: t.TempDir(), Host: "example-host", Module: "hosts/example-host/ctdev.nix"}
	var out bytes.Buffer
	change, err := Apply(sysutil.Opts{DryRun: true, Stdout: &out}, cfg, "tailscale", true, testDecl, "example-user")
	if err != nil || !change.Changed {
		t.Fatalf("dry-run Apply = %+v, %v", change, err)
	}
	if diff := out.String(); diff != change.Diff || !strings.Contains(diff, "+   services.tailscale.enable = true;") {
		t.Errorf("dry-run output = %q, want diff including the service", diff)
	}
	if _, err := os.Stat(filepath.Join(cfg.Flake, "hosts")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run created a directory, stat error = %v", err)
	}
}

func TestRenderProfileQuotesKeyword(t *testing.T) {
	got, err := RenderProfile([]string{"zsh"}, testDecl, "if")
	if err != nil || !strings.Contains(got, `users.users."if".shell`) {
		t.Fatalf("RenderProfile with Nix keyword login = %q, %v", got, err)
	}
}

func TestApplyPreservesProfileModule(t *testing.T) {
	cfg := Config{Flake: t.TempDir(), Host: "example-host", Module: "profile.nix"}
	path := filepath.Join(cfg.Flake, cfg.Module)
	before, err := RenderProfile([]string{"gh"}, testDecl, "example")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{false, true} {
		for _, add := range []bool{false, true} {
			change, err := Apply(sysutil.Opts{DryRun: dryRun}, cfg, "gh", add, testDecl, "example")
			if err == nil || !strings.Contains(err.Error(), "profile render") || change.Changed {
				t.Fatalf("Apply dryRun=%t add=%t: %+v, %v", dryRun, add, change, err)
			}
		}
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != before {
		t.Fatalf("profile changed: %q, %v", after, err)
	}
}
