package managed

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
	"github.com/pelletier/go-toml/v2"
)

// Each deployment file belongs to one machine. An instance file can be
// shared across deployments. Physical devices can omit the instance file.
type machine struct {
	Target     string
	Instance   string
	Deployment string
	current    profile.Result
}

func (m machine) assignments() []string {
	if m.Instance == "" {
		return []string{m.Deployment}
	}
	return []string{m.Instance, m.Deployment}
}

// Decode keys exactly. Struct field matching would silently accept both
// "deployment" and "Deployment" and redirect the edit to the second file.
func parseCatalog(data string) (string, map[string]machine, error) {
	var raw map[string]any
	if err := toml.Unmarshal([]byte(data), &raw); err != nil {
		return "", nil, err
	}
	dir, _ := raw["profiles_dir"].(string)
	entries, _ := raw["machines"].(map[string]any)
	if len(raw) != 2 || !filepath.IsLocal(dir) || filepath.Clean(dir) != dir || len(entries) == 0 {
		return "", nil, fmt.Errorf("expected a relative profiles_dir and a machines table")
	}
	machines := make(map[string]machine, len(entries))
	for id, value := range entries {
		fields, _ := value.(map[string]any)
		target, _ := fields["target"].(string)
		deployment, _ := fields["deployment"].(string)
		instance, ok := fields["instance"].(string)
		if id == "" || strings.IndexFunc(id, unicode.IsControl) >= 0 || deployment == "" || (target != "nixos" && target != "macos") {
			return "", nil, fmt.Errorf("invalid machine %q: expected target (nixos or macos) and deployment", id)
		}
		if len(fields) != 2 && !(len(fields) == 3 && ok && instance != "") {
			return "", nil, fmt.Errorf("machine %q accepts only target, deployment and optional instance", id)
		}
		machines[id] = machine{Target: target, Instance: instance, Deployment: deployment}
	}
	return dir, machines, nil
}

// Catalog is the snapshot used to choose a scope and review its consumers.
type Catalog struct {
	path, selected, profilesDir string
	machines                    map[string]machine
	inputs                      map[string]string
	files                       map[string]os.FileInfo
	scopes                      map[string]map[string]string // machine -> scope -> absolute path
}

func (c *Catalog) directory() string { return filepath.Dir(c.path) }

// Reject non-canonical paths and symlinks so two names cannot inadvertently
// give the same file different scopes or redirect a write outside the checkout.
func (c *Catalog) input(rel string) (string, error) {
	if strings.IndexFunc(rel, unicode.IsControl) >= 0 || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !strings.HasSuffix(rel, ".toml") {
		return "", fmt.Errorf("expected a relative TOML path, got %q", rel)
	}
	path := filepath.Join(c.directory(), rel)
	if _, loaded := c.inputs[path]; loaded {
		return path, nil
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if real != path {
		return "", fmt.Errorf("symlink in %q", rel)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected a regular file at %q", rel)
	}
	for other, prev := range c.files {
		if os.SameFile(info, prev) {
			return "", fmt.Errorf("%q aliases %q", path, other)
		}
	}
	c.files[path] = info
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	c.inputs[path] = string(data)
	return path, nil
}

// Open loads the catalog and every machine's declared profile references.
// Nothing is inferred from the layout of the caller's repository.
func Open(catalogPath, name string) (*Catalog, error) {
	abs, err := filepath.Abs(catalogPath)
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	c := &Catalog{
		path: filepath.Join(dir, filepath.Base(abs)), selected: name,
		inputs: map[string]string{}, files: map[string]os.FileInfo{},
		scopes: map[string]map[string]string{},
	}
	if _, err = c.input(filepath.Base(abs)); err != nil {
		return nil, err
	}
	profilesDir, machines, err := parseCatalog(c.inputs[c.path])
	if err != nil {
		return nil, fmt.Errorf("managed catalog %q: %w", catalogPath, err)
	}
	if _, ok := machines[name]; !ok {
		return nil, fmt.Errorf("unknown managed machine %q", name)
	}
	c.profilesDir = filepath.Join(dir, profilesDir)
	c.machines = machines
	roles := map[string]string{c.path: "catalog"}
	for _, id := range slices.Sorted(maps.Keys(c.machines)) {
		m := c.machines[id]
		files := map[string]string{}
		c.scopes[id] = files
		for _, role := range []string{"instance", "deployment"} {
			rel := m.Deployment
			if role == "instance" {
				rel = m.Instance
				if rel == "" {
					continue
				}
			}
			path, err := c.input(rel)
			if err != nil {
				return nil, fmt.Errorf("machine %q %s: %w", id, role, err)
			}
			if prev := roles[path]; prev != "" && !(prev == "instance" && role == "instance") {
				return nil, fmt.Errorf("%q already used as %s, cannot use as %s", rel, prev, role)
			}
			roles[path] = role
			files[role] = path
			refs, err := profile.References([]byte(c.inputs[path]))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", rel, err)
			}
			for _, p := range refs {
				shared, err := c.input(filepath.Join(profilesDir, p+".toml"))
				if err != nil {
					return nil, fmt.Errorf("profile %q: %w", p, err)
				}
				if prev := roles[shared]; prev != "" && prev != "profile" {
					return nil, fmt.Errorf("%q already used as %s", shared, prev)
				}
				roles[shared] = "profile"
				files["profile:"+p] = shared
			}
		}
		m.Instance = files["instance"]
		m.Deployment = files["deployment"]
		m.current, err = profile.Resolve(m.Target, c.profilesDir, m.assignments())
		if err != nil {
			return nil, fmt.Errorf("machine %q: %w", id, err)
		}
		c.machines[id] = m
	}
	return c, nil
}

// Scopes returns the destinations the selected machine already consumes.
func (c *Catalog) Scopes() []string {
	return slices.Sorted(maps.Keys(c.scopes[c.selected]))
}

// Consumers counts machines using the same file, even if another scope
// would also supply the requested component.
func (c *Catalog) Consumers(scope string, platformOnly bool) int {
	return len(c.consumers(scope, platformOnly))
}

func (c *Catalog) consumers(scope string, platformOnly bool) []string {
	path := c.scopes[c.selected][scope]
	var ids []string
	for id, m := range c.machines {
		if path != "" && c.scopes[id][scope] == path && (!platformOnly || m.Target == c.machines[c.selected].Target) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Inputs returns the same files used for editing when resolving or rendering
// the selected machine. The target must match the requested platform.
func (c *Catalog) Inputs(target string) (string, []string, error) {
	m := c.machines[c.selected]
	if m.Target != target {
		return "", nil, fmt.Errorf("machine %q targets %s, requested %s", c.selected, m.Target, target)
	}
	return c.profilesDir, m.assignments(), nil
}
