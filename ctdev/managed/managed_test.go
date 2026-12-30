package managed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const example = `profiles_dir = "profiles"
[machines.alpha]
target = "nixos"
assignment = "alpha.toml"
[machines.beta]
target = "nixos"
assignment = "beta.toml"
[machines.laptop]
target = "macos"
assignment = "laptop.toml"
`

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixture(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("profiles", 0700); err != nil {
		t.Fatal(err)
	}
	put(t, "catalog.toml", example)
	put(t, "profiles/tools.toml", `components = ["gh"]`)
	put(t, "alpha.toml", `profiles = ["tools"]
components = ["gh"]`)
	put(t, "beta.toml", `profiles = ["tools"]`)
	put(t, "laptop.toml", `profiles = ["tools"]`)
}

func load(t *testing.T, name string) *Catalog {
	t.Helper()
	c, err := Open("catalog.toml", name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestScopesAndInputs(t *testing.T) {
	fixture(t)
	c := load(t, "alpha")
	if !slices.Equal(c.Scopes(), []string{"machine", "profile:tools"}) {
		t.Fatal(c.Scopes())
	}
	if c.Consumers("machine", false) != 1 ||
		c.Consumers("profile:tools", false) != 3 || c.Consumers("profile:tools", true) != 2 {
		t.Fatal("scope counts disagree with the catalog")
	}
	if _, _, err := c.Inputs("macos"); err == nil {
		t.Fatal("wrong platform accepted")
	}
	dir, files, err := c.Inputs("nixos")
	if err != nil || filepath.Base(dir) != "profiles" || len(files) != 1 || filepath.Base(files[0]) != "alpha.toml" {
		t.Fatal(dir, files, err)
	}
	mac := load(t, "laptop")
	if !slices.Equal(mac.Scopes(), []string{"machine", "profile:tools"}) {
		t.Fatal(mac.Scopes())
	}
	for _, scope := range []string{"deployment", "instance", "profile:other", "profile:../bad", ""} {
		if _, err := mac.Plan(scope, []string{"gh"}, true, false); err == nil {
			t.Errorf("accepted %q", scope)
		}
	}
	if _, err := Open("catalog.toml", "absent"); err == nil {
		t.Fatal("accepted missing machine")
	}
}

func TestPlanScopes(t *testing.T) {
	for _, tc := range []struct {
		scope, title, file string
		consumers          []string
	}{
		{"machine", "This machine only", "alpha.toml", []string{"alpha"}},
		{"profile:tools", "Profile: tools", "profiles/tools.toml", []string{"alpha", "beta", "laptop"}},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			fixture(t)
			before := read(t, tc.file)
			plan, err := load(t, "alpha").Plan(tc.scope, []string{"zed"}, true, false)
			if err != nil {
				t.Fatal(err)
			}
			if !plan.Changed() || read(t, tc.file) != before || !strings.HasPrefix(plan.String(), tc.title+" ("+filepath.FromSlash(tc.file)+")\n") {
				t.Fatal(plan)
			}
			for _, id := range []string{"alpha", "beta", "laptop"} {
				if strings.Contains(plan.String(), "\n"+id+" (") != slices.Contains(tc.consumers, id) {
					t.Fatal(plan)
				}
			}
			if err := plan.Write(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(read(t, tc.file), "zed") {
				t.Fatal("missing edit")
			}
			if info, err := os.Stat(tc.file); err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("permissions changed: %v", err)
			}
			again, err := load(t, "alpha").Plan(tc.scope, []string{"zed"}, true, false)
			if err != nil || again.Changed() || again.Write() != nil {
				t.Fatal(again, err)
			}
		})
	}
}

func TestSharedCompatibilityAndRetention(t *testing.T) {
	fixture(t)
	c := load(t, "laptop")
	if _, err := c.Plan("profile:tools", []string{"rust"}, true, false); err == nil || !strings.Contains(err.Error(), "alpha") {
		t.Fatalf("missed NixOS rejection: %v", err)
	}
	p, err := c.Plan("profile:tools", []string{"codex"}, true, true)
	if err != nil || !strings.Contains(p.String(), "[macos]") || !strings.Contains(p.String(), "+ nodenv") || strings.Contains(p.String(), "alpha") {
		t.Fatal(p, err)
	}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	p, err = load(t, "alpha").Plan("profile:tools", []string{"gh"}, false, false)
	if err != nil || !strings.Contains(p.String(), "keep gh") || strings.Count(p.String(), "- gh\n") != 2 {
		t.Fatal(p, err)
	}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	if read(t, "alpha.toml") != `profiles = ["tools"]
components = ["gh"]` {
		t.Fatal("lost other source")
	}
}

func TestStaleProposal(t *testing.T) {
	fixture(t)
	c := load(t, "alpha")
	p, err := c.Plan("profile:tools", []string{"gh"}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	put(t, "beta.toml", `components = ["gh"]`)
	if err := p.Write(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("expected stale error, got %v", err)
	}
	if read(t, "profiles/tools.toml") != `components = ["gh"]` {
		t.Fatal("wrote stale plan")
	}
}

func TestCompetingPlans(t *testing.T) {
	fixture(t)
	c := load(t, "alpha")
	first, err := c.Plan("machine", []string{"zed"}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Plan("machine", []string{"zsh"}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Write(); err != nil {
		t.Fatal(err)
	}
	if err := second.Write(); err == nil {
		t.Fatal("overwrote a newer edit")
	}
	if got := read(t, "alpha.toml"); got != `profiles = ["tools"]
components = ["gh", "zed"]` {
		t.Fatal(got)
	}
}

func TestInvalidCatalog(t *testing.T) {
	fixture(t)
	for _, text := range []string{
		example + "TARGET = \"nixos\"\n", example + "Assignment = \"alpha.toml\"\n",
		strings.Replace(example, "beta.toml", "alpha.toml", 1),
		strings.Replace(example, "beta.toml", "catalog.toml", 1),
		strings.Replace(example, "alpha.toml", "", 1),
		strings.Replace(example, "alpha.toml", "profiles/tools.toml", 1),
		strings.Replace(example, "alpha.toml", "../outside.toml", 1),
		strings.Replace(example, "macos", "other", 1),
		strings.Replace(example, "profiles_dir", "typo", 1),
		"malformed",
	} {
		put(t, "catalog.toml", text)
		if _, err := Open("catalog.toml", "alpha"); err == nil {
			t.Errorf("accepted %s", text)
		}
	}
}

func TestRefuseAliasedInputs(t *testing.T) {
	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		fixture(t)
		if err := os.Remove("beta.toml"); err != nil {
			t.Fatal(err)
		}
		if err := link("alpha.toml", "beta.toml"); err != nil {
			t.Skip(err)
		}
		if _, err := Open("catalog.toml", "alpha"); err == nil {
			t.Fatal("accepted aliased assignments")
		}
	}
}

func TestLegacyCatalog(t *testing.T) {
	fixture(t)
	for _, fields := range []string{
		"instance = \"common.toml\"\ndeployment = \"alpha.toml\"",
		"deployment = \"alpha.toml\"",
		"assignment = \"alpha.toml\"\ninstance = \"common.toml\"",
	} {
		put(t, "catalog.toml", strings.Replace(example, `assignment = "alpha.toml"`, fields, 1))
		_, err := Open("catalog.toml", "alpha")
		if err == nil || !strings.Contains(err.Error(), "combine") || !strings.Contains(err.Error(), "assignment") {
			t.Fatalf("expected migration guidance for %q, got %v", fields, err)
		}
	}
}

func TestMultipleProfilesAndDependency(t *testing.T) {
	fixture(t)
	put(t, "profiles/work.toml", `components = ["codex"]`)
	put(t, "laptop.toml", `profiles = ["work", "tools", "work"]
components = ["nodenv"]`)
	c := load(t, "laptop")
	if !slices.Equal(c.Scopes(), []string{"machine", "profile:tools", "profile:work"}) {
		t.Fatal(c.Scopes())
	}
	p, err := c.Plan("machine", []string{"nodenv"}, false, false)
	if err != nil || !p.Changed() || !strings.Contains(p.String(), "keep nodenv (required by codex)") {
		t.Fatalf("expected dependency retention: %v, %v", p, err)
	}
}

func TestMachineOnly(t *testing.T) {
	fixture(t)
	put(t, "alpha.toml", "components = []\n")
	c := load(t, "alpha")
	if !slices.Equal(c.Scopes(), []string{"machine"}) || c.Consumers("profile:tools", false) != 0 {
		t.Fatalf("unexpected scopes: %v", c.Scopes())
	}
	if _, err := c.Plan("profile:tools", []string{"gh"}, true, false); err == nil {
		t.Fatal("accepted a profile that this machine does not use")
	}
}
