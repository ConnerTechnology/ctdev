package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
	"github.com/spf13/cobra"
)

func managedFixture(t *testing.T, interactive bool) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("ACCESSIBLE", "")
	for _, key := range []string{"CTDEV_MANAGED", "CTDEV_MACHINE"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	oldInteractive := interactiveTerminal
	oldBatch, oldForce, oldDryRun := flagBatch, flagForce, flagDryRun
	interactiveTerminal = func() bool { return interactive }
	t.Cleanup(func() {
		interactiveTerminal = oldInteractive
		flagBatch, flagForce, flagDryRun = oldBatch, oldForce, oldDryRun
	})
	if err := os.Mkdir("profiles", 0700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		"catalog.toml": `profiles_dir = "profiles"
[machines.example]
target = "nixos"
instance = "instance.toml"
deployment = "deployment.toml"
`,
		"instance.toml":       "profiles = [\"tools\"]\n",
		"deployment.toml":     "components = []\n",
		"profiles/tools.toml": "components = [\"gh\"]\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A managed operation must not even probe the local computer.
	unexpected := func(context.Context, component.ExecOpts) error {
		t.Error("ran a local installer or uninstaller")
		return nil
	}
	component.RegisterForTest(t, component.Component{
		Name: "example-tool", SupportedOS: []component.OS{component.OSAny},
		Root: component.RootNever, Nix: &nixos.Decl{Packages: []string{"example"}},
		Detect:    func() bool { t.Error("ran local detection"); return false },
		GoInstall: unexpected, GoUninstall: unexpected,
	})
}

// Fresh flags keep these invocations independent of other command tests.
func managedCommand(input string, command *cobra.Command, args ...string) (string, error) {
	cmd := &cobra.Command{Use: command.Use, RunE: command.RunE, SilenceErrors: true, SilenceUsage: true}
	addManagedFlags(cmd)
	cmd.Flags().BoolVar(&flagBatch, "batch", false, "")
	cmd.Flags().BoolVar(&flagForce, "force", false, "")
	cmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetIn(strings.NewReader(input))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func managedRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManagedScopePrompt(t *testing.T) {
	managedFixture(t, true)
	t.Setenv("CTDEV_MANAGED", "catalog.toml")
	t.Setenv("CTDEV_MACHINE", "example")
	before := managedRead(t, "deployment.toml")
	for _, input := range []string{"1\n", "1\nn\n", "1\n\n"} {
		out, err := managedCommand(input, installCmd, "example-tool")
		if err != nil {
			t.Fatal(err)
		}
		plan, _, ok := strings.Cut(out, "Write this change")
		if !ok || !strings.Contains(plan, "1. deployment") || !strings.Contains(plan, "profile:tools") ||
			!strings.Contains(plan, "example-tool") || !strings.Contains(plan, "deployment.toml") {
			t.Fatalf("missing scope or plan before confirmation: %s", out)
		}
		if managedRead(t, "deployment.toml") != before {
			t.Fatal("changed deployment without confirmation")
		}
	}
	if _, err := managedCommand("1\nyes\n", installCmd, "example-tool"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(managedRead(t, "deployment.toml"), "example-tool") {
		t.Fatal("missing deployment change")
	}
}

func TestManagedAccessibleTerminalConfirmsWrite(t *testing.T) {
	managedFixture(t, true)
	t.Setenv("ACCESSIBLE", "1")
	before := managedRead(t, "deployment.toml")
	out, err := managedCommand("n\n", installCmd, "example-tool", "--managed", "catalog.toml",
		"--machine", "example", "--scope", "deployment")
	if err != nil || !strings.Contains(out, "Write this change") || managedRead(t, "deployment.toml") != before {
		t.Fatalf("expected confirmation and unchanged checkout: %v, %q", err, out)
	}
}

func TestManagedBatch(t *testing.T) {
	managedFixture(t, false)
	t.Setenv("CTDEV_MANAGED", "missing.toml")
	t.Setenv("CTDEV_MACHINE", "other")
	file := filepath.Join("profiles", "tools.toml")
	before := managedRead(t, file)
	flags := []string{"--managed", "catalog.toml", "--machine", "example", "--scope", "profile:tools", "--platform-only", "example-tool"}
	out, err := managedCommand("", installCmd, append(flags, "--dry-run")...)
	if err != nil || !strings.Contains(out, "example-tool") || managedRead(t, file) != before {
		t.Fatalf("dry run: %v, %s", err, out)
	}
	if _, err = managedCommand("", installCmd, flags...); err != nil {
		t.Fatal(err)
	}
	if got := managedRead(t, file); !strings.Contains(got, "nixos") || !strings.Contains(got, "example-tool") {
		t.Fatalf("expected NixOS-only change in %s: %s", file, got)
	}
	if _, err = managedCommand("", uninstallCmd, append(flags, "--batch")...); err != nil {
		t.Fatal(err)
	}
	if got := managedRead(t, file); strings.Contains(got, "example-tool") || !strings.Contains(got, "gh") {
		t.Fatalf("unexpected profile after removal: %s", got)
	}
}

func TestManagedNeverFallsBack(t *testing.T) {
	managedFixture(t, false)
	for _, cmd := range []*cobra.Command{installCmd, uninstallCmd} {
		for _, args := range [][]string{
			{"--managed=", "example-tool"},
			{"--managed", "missing.toml", "--machine", "example", "--scope", "deployment", "example-tool"},
			{"--machine", "example", "example-tool"},
			{"--scope", "instance", "example-tool"},
			{"--platform-only=false", "example-tool"},
			{"--managed", "catalog.toml", "--machine", "example", "example-tool"},
			{"--managed", "catalog.toml", "--machine", "example", "--scope", "deployment"},
			{"--managed", "catalog.toml", "--machine", "example", "--scope", "deployment", "--force", "example-tool"},
		} {
			if _, err := managedCommand("", cmd, args...); err == nil {
				t.Errorf("expected refusal for %s %v", cmd.Name(), args)
			}
		}
	}
	for _, key := range []string{"CTDEV_MANAGED", "CTDEV_MACHINE"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			if _, err := managedCommand("", installCmd, "example-tool"); err == nil {
				t.Fatal("empty managed setting fell back to local installation")
			}
		})
	}
}

func TestManagedProfileInputs(t *testing.T) {
	managedFixture(t, false)
	t.Setenv("CTDEV_MANAGED", "catalog.toml")
	t.Setenv("CTDEV_MACHINE", "example")
	if err := os.WriteFile("deployment.toml", []byte(`components = ["zsh"]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"resolve", "--json"}, {"render", "--user", "example"}} {
		managed := []string{"--managed", "catalog.toml", "--machine", "example"}
		request := append(command, "--target", "nixos")
		got, err := runProfile(append(request, managed...)...)
		if err != nil || !strings.Contains(got, "gh") || !strings.Contains(got, "zsh") {
			t.Fatalf("expected shared and deployment components: %v, %s", err, got)
		}
		for _, args := range [][]string{
			nil,
			{"--managed", "catalog.toml"},
			{"--machine", "example"},
			{"--managed", "catalog.toml", "--machine", "other"},
			{"--target", "macos", "--managed", "catalog.toml", "--machine", "example"},
			{"--managed", "catalog.toml", "--machine", "example", "instance.toml"},
			{"--managed", "catalog.toml", "--machine", "example", "--profiles-dir", "profiles"},
		} {
			got, err := runProfile(append(request, args...)...)
			if err == nil || got != "" {
				t.Errorf("expected error and empty stdout for %v %v, got %v and %q", request, args, err, got)
			}
		}
	}
}
