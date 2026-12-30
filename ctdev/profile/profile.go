package profile

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/pelletier/go-toml/v2"
)

// Result lists each component once, before all components which require it.
type Result struct {
	Target     string  `json:"target"`
	Components []Entry `json:"components"`
}

// Entry explains both direct selection (profile:<name> or assignment:<path>)
// and dependency edges. A component may be selected both ways.
type Entry struct {
	Name       string   `json:"name"`
	Sources    []string `json:"sources"`
	RequiredBy []string `json:"required_by"`
}

var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Resolve combines assignments and their shared profiles. Only assignments can
// name profiles. Each profile name refers to <name>.toml within profilesDir.
func Resolve(target string, profilesDir string, assignments []string) (Result, error) {
	if target != "nixos" && target != "macos" {
		return Result{}, fmt.Errorf("unsupported target %q: choose nixos or macos", target)
	}
	if len(assignments) == 0 {
		return Result{}, fmt.Errorf("provide at least one assignment file")
	}

	sources := make(map[string][]string)
	profiles := make(map[string]bool)
	for _, path := range assignments {
		data, err := os.ReadFile(path)
		if err != nil {
			return Result{}, err
		}
		if err := collect(data, target, "assignment:"+path, profiles, sources); err != nil {
			return Result{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	if len(profiles) > 0 {
		if profilesDir == "" {
			return Result{}, fmt.Errorf("a profiles directory is required for shared profiles")
		}
		// Profile names come from a file. Constrain symlinks as well as paths.
		root, err := os.OpenRoot(profilesDir)
		if err != nil {
			return Result{}, err
		}
		defer root.Close()
		for _, name := range slices.Sorted(maps.Keys(profiles)) {
			data, err := root.ReadFile(name + ".toml")
			if err != nil {
				return Result{}, fmt.Errorf("profile %q: %w", name, err)
			}
			if err := collect(data, target, "profile:"+name, nil, sources); err != nil {
				return Result{}, fmt.Errorf("profile %q: %w", name, err)
			}
		}
	}
	return expand(target, sources, component.Registry)
}

// collect uses exact TOML keys. Struct decoding permits case-insensitive
// matches, which could silently merge two different declarations.
func collect(data []byte, target, source string, profiles map[string]bool, sources map[string][]string) error {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(doc)) {
		raw := doc[key]
		switch key {
		case "profiles":
			if profiles == nil {
				return fmt.Errorf("shared profiles cannot reference other profiles")
			}
		case "components":
		case "macos", "nixos":
			table, ok := raw.(map[string]any)
			if !ok || len(table) != 1 || table["components"] == nil {
				return fmt.Errorf("[%s] must contain only components", key)
			}
			raw = table["components"]
		default:
			return fmt.Errorf("unknown field %q", key)
		}
		names, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s must specify a list of names", key)
		}
		for _, item := range names {
			name, ok := item.(string)
			if !ok {
				return fmt.Errorf("%s names must be strings", key)
			}
			if key == "profiles" {
				if !profileName.MatchString(name) {
					return fmt.Errorf("invalid profile name %q", name)
				}
				profiles[name] = true
				continue
			}
			if component.FindByName(name) == nil {
				return fmt.Errorf("unknown component %q", name)
			}
			if key == "components" || key == target {
				sources[name] = append(sources[name], source)
			}
		}
	}
	return nil
}

func expand(target string, sources map[string][]string, registry []component.Component) (Result, error) {
	platform := component.OSMacOS
	if target == "nixos" {
		platform = component.OSLinux
	}
	byName := make(map[string]*component.Component, len(registry))
	for i := range registry {
		byName[registry[i].Name] = &registry[i]
	}
	order := component.ResolveDependencies(registry, slices.Sorted(maps.Keys(sources)))
	out := Result{Target: target, Components: make([]Entry, len(order))}
	resolved := make(map[string]*Entry)
	for i, name := range order {
		c := byName[name]
		if c == nil {
			return Result{}, fmt.Errorf("unknown dependency %q", name)
		}
		if !c.SupportsOS(platform) {
			return Result{}, fmt.Errorf("component %q is unsupported on %s", name, target)
		}
		if target == "nixos" && c.Nix == nil {
			return Result{}, fmt.Errorf("no NixOS declaration for %q", name)
		}
		for _, dep := range c.Dependencies {
			entry := resolved[dep]
			if entry == nil {
				return Result{}, fmt.Errorf("dependency cycle between %q and %q", name, dep)
			}
			entry.RequiredBy = append(entry.RequiredBy, name)
		}
		slices.Sort(sources[name])
		out.Components[i] = Entry{Name: name, Sources: append([]string{}, slices.Compact(sources[name])...), RequiredBy: []string{}}
		resolved[name] = &out.Components[i]
	}
	for _, entry := range resolved {
		slices.Sort(entry.RequiredBy)
		entry.RequiredBy = slices.Compact(entry.RequiredBy)
	}
	return out, nil
}
