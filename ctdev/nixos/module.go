package nixos

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/secretfile"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Decl describes a component's nixpkgs attributes and complete Nix statements.
// Settings may interpolate the login name with {user}.
type Decl struct {
	Packages []string
	Settings []string
}

// Change describes an edit to the generated module, including a dry-run edit.
type Change struct {
	Path    string
	Changed bool
	Diff    string
}

const marker = "# ctdev-components:"

// Parse reads only the marker. The registry supplies the generated module body.
func Parse(module string) []string {
	for line := range strings.SplitSeq(module, "\n") {
		if names, ok := strings.CutPrefix(line, marker); ok {
			return strings.Fields(names)
		}
	}
	return nil
}

var loginName = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// Render builds the entire module from its component names and the registry.
func Render(names []string, lookup func(string) *Decl, username string) (string, error) {
	names = sortedUnique(names)
	var packages, settings []string
	for _, name := range names {
		decl := lookup(name)
		if decl == nil {
			return "", fmt.Errorf("no NixOS declaration for %q", name)
		}
		packages = append(packages, decl.Packages...)
		for _, setting := range decl.Settings {
			if strings.Contains(setting, "{user}") {
				if !loginName.MatchString(username) {
					return "", fmt.Errorf("invalid NixOS login name %q", username)
				}
				setting = strings.ReplaceAll(setting, "{user}", username)
			}
			settings = append(settings, setting)
		}
	}

	var b strings.Builder
	b.WriteString("# Managed by ctdev. Do not edit by hand: `ctdev install` and `ctdev uninstall` rewrite this file.\n")
	b.WriteString(marker)
	if len(names) > 0 {
		fmt.Fprintf(&b, " %s", strings.Join(names, " "))
	}
	b.WriteString("\n{ pkgs, lib, ... }:\n{\n")
	if len(packages) > 0 {
		b.WriteString("  environment.systemPackages = with pkgs; [\n")
		for _, pkg := range sortedUnique(packages) {
			fmt.Fprintf(&b, "    %s\n", pkg)
		}
		b.WriteString("  ];\n")
	}
	for _, setting := range settings {
		fmt.Fprintf(&b, "  %s\n", setting)
	}
	b.WriteString("}\n")
	return b.String(), nil
}

func sortedUnique(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

// Declared lists components in the selected module, including those that have
// been declared but have never been activated by a rebuild.
func Declared(cfg Config) ([]string, error) {
	data, err := readModule(filepath.Join(cfg.Flake, cfg.Module))
	return Parse(data), err
}

func readModule(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

// Apply adds or removes a component from the marker and regenerates the module.
// Dry-run sends the diff to o.Stdout and leaves the checkout untouched.
func Apply(o sysutil.Opts, cfg Config, name string, add bool, lookup func(string) *Decl, username string) (Change, error) {
	path := filepath.Join(cfg.Flake, cfg.Module)
	if !o.DryRun {
		// Lock the stable checkout directory so concurrent edits can't each
		// render from the same marker and discard the other's declaration.
		unlock, err := sysutil.LockDir(cfg.Flake)
		if err != nil {
			return Change{}, err
		}
		defer unlock()
	}
	before, err := readModule(path)
	if err != nil {
		return Change{}, err
	}
	change := Change{Path: path}
	if !add && before == "" {
		return change, nil
	}

	names := Parse(before)
	if add {
		names = append(names, name)
	} else {
		names = slices.DeleteFunc(names, func(declared string) bool { return declared == name })
	}
	after, err := Render(names, lookup, username)
	if err != nil {
		return Change{}, err
	}
	if before == after {
		return change, nil
	}
	change.Changed = true
	change.Diff = fmt.Sprintf("--- %s\n+++ %s\n%s", path, path, sysutil.LineDiff(before, after))
	if o.DryRun {
		if o.Stdout != nil {
			fmt.Fprint(o.Stdout, change.Diff)
		}
		return change, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Change{}, err
	}
	if err := secretfile.WriteAtomic(path, []byte(after), 0o644); err != nil {
		return Change{}, err
	}
	return change, nil
}
