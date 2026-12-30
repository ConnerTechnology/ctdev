package managed

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
	"github.com/ConnerTechnology/ctdev/ctdev/secretfile"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Plan holds a single proposed worktree edit and its effect on every consumer.
type Plan struct {
	catalog     *Catalog
	path        string
	replacement []byte
	summary     string
}

func (p *Plan) String() string { return p.summary }
func (p *Plan) Changed() bool  { return p.replacement != nil }

// Plan edits only direct selections, leaving dependencies to the resolver.
// A shared file may affect other operating systems. Resolve each consumer
// before offering to write the TOML, including in noninteractive mode.
func (c *Catalog) Plan(scope string, names []string, add, platformOnly bool) (*Plan, error) {
	path, ok := c.scopes[c.selected][scope]
	if !ok {
		return nil, fmt.Errorf("scope %q unavailable for %q (choose %s)", scope, c.selected, strings.Join(c.Scopes(), ", "))
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("specify at least one component")
	}
	table := ""
	if platformOnly {
		table = c.machines[c.selected].Target
	}
	original := c.inputs[path]
	next, err := profile.EditComponents([]byte(original), table, names, add)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	file, err := filepath.Rel(c.directory(), path)
	if err != nil {
		return nil, err
	}
	p := &Plan{catalog: c, path: path}
	var summary strings.Builder
	title := "This machine only"
	if name, shared := strings.CutPrefix(scope, "profile:"); shared {
		title = "Profile: " + name
	}
	fmt.Fprintf(&summary, "%s (%s)\n", title, file)
	if string(next) == original {
		fmt.Fprintln(&summary, "No change to the selected component list.")
	} else {
		p.replacement = next
		summary.WriteString(sysutil.LineDiff(original, string(next)))
	}

	for _, id := range c.consumers(scope, platformOnly) {
		m := c.machines[id]
		after, err := profile.ResolveWith(m.Target, c.profilesDir, []string{m.Assignment}, path, next)
		if err != nil {
			return nil, fmt.Errorf("machine %q: %w", id, err)
		}
		fmt.Fprintf(&summary, "%s (%s)\n", id, m.Target)
		printChanges(&summary, m.current, after, names)
	}
	p.summary = summary.String()
	return p, nil
}

func printChanges(out *strings.Builder, before, after profile.Result, requested []string) {
	seen := make(map[string]bool)
	for _, entry := range before.Components {
		seen[entry.Name] = true
	}
	for _, entry := range after.Components {
		if !seen[entry.Name] {
			fmt.Fprintf(out, "  + %s\n", entry.Name)
		} else if slices.Contains(requested, entry.Name) {
			why := slices.Clone(entry.Sources)
			if len(entry.RequiredBy) > 0 {
				why = append(why, "required by "+strings.Join(entry.RequiredBy, ", "))
			}
			fmt.Fprintf(out, "  keep %s (%s)\n", entry.Name, strings.Join(why, ", "))
		}
		delete(seen, entry.Name)
	}
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		fmt.Fprintf(out, "  - %s\n", name)
	}
}

// Write rechecks all inputs under the same directory lock used by other
// ctdev writers. A changed assignment can change who would receive the edit.
func (p *Plan) Write() error {
	if !p.Changed() {
		return nil
	}
	c := p.catalog
	unlock, err := sysutil.LockDir(c.directory())
	if err != nil {
		return err
	}
	defer unlock()
	current, err := Open(c.path, c.selected)
	if err != nil {
		return err
	}
	if !maps.Equal(current.inputs, c.inputs) {
		return fmt.Errorf("managed configuration changed during review, run the command again")
	}
	info, err := os.Lstat(p.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected regular file at %q", p.path)
	}
	return secretfile.WriteAtomic(p.path, p.replacement, info.Mode().Perm())
}
