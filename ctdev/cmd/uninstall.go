package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	comp "github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/picker"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/progress"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/spf13/cobra"
)

var uninstallCmd = &cobra.Command{
	Use:   "uninstall [component...]",
	Short: "Uninstall components",
	Long: "Uninstall one or more components. Run without arguments for interactive picker.\n" +
		"Run 'ctdev uninstall ctops' separately to remove the retired CLI from ~/.local/bin.",
	RunE:              runUninstall,
	ValidArgsFunction: completeComponentNames,
}

func init() {
	addManagedFlags(uninstallCmd)
	rootCmd.AddCommand(uninstallCmd)
}

func runUninstall(cmd *cobra.Command, args []string) error {
	if managedRequested(cmd) {
		return editManaged(cmd, args, false)
	}
	if len(args) == 1 && args[0] == "ctops" {
		return uninstallLegacyCTops(cmd.OutOrStdout())
	}
	var selected []string
	p := platform.Detect()

	if len(args) > 0 {
		for _, name := range args {
			if comp.FindByName(name) == nil {
				return fmt.Errorf("unknown component: %s", name)
			}
		}
		selected = installedOrForced(cmd.OutOrStdout(), args, p.PackageManager)
		if len(selected) == 0 {
			return nil
		}
	} else if isBatchMode() {
		return fmt.Errorf("no components specified (batch mode requires arguments)")
	} else {
		installed, err := uninstallableComponents(p.PackageManager)
		if err != nil {
			return err
		}
		var installedComps []comp.Component
		for i := range comp.Registry {
			if installed[comp.Registry[i].Name] {
				installedComps = append(installedComps, comp.Registry[i])
			}
		}
		if len(installedComps) == 0 {
			fmt.Println(styles.Dimmed.Render("No components installed."))
			return nil
		}
		osType := comp.OS(p.OS)
		m := picker.New(installedComps, installed, osType, picker.ModeUninstall, flagDryRun)
		p := tea.NewProgram(&m)
		result, err := p.Run()
		resetTerminal()
		if err != nil {
			return err
		}
		pickerResult := result.(*picker.Model).GetResult()
		if pickerResult.Quit {
			return nil
		}
		if len(pickerResult.Selected) == 0 {
			fmt.Println("No components selected.")
			return nil
		}
		selected = pickerResult.Selected
	}

	if !flagDryRun && comp.UninstallNeedsRoot(p.PackageManager, selected) {
		if err := ensureSudo(cmdContext(cmd)); err != nil {
			return fmt.Errorf("sudo required for uninstall: %w", err)
		}
	}
	return runWithProgress(cmdContext(cmd), progressOperation{
		mode:  progress.ModeUninstall,
		names: selected,
	})
}

// Keep the explicit uninstall available for existing users without offering
// the retired tool in the component picker, profiles or update scans.
func uninstallLegacyCTops(out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	rel := filepath.Join(".local", "bin", "ctops")
	path := filepath.Join(home, rel)
	info, err := root.Lstat(rel)
	if os.IsNotExist(err) {
		fmt.Fprintln(out, "ctops isn't installed.")
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("refusing to remove %s because it is not a regular executable", path)
	}
	if flagDryRun {
		fmt.Fprintf(out, "[dry-run] would remove %s\n", path)
		return nil
	}
	if err := root.Remove(rel); err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed %s\n", path)
	return nil
}

// installedOrForced drops the named components that aren't installed, saying
// so, unless --force. Detection can miss a leftover (an older kopia than the
// pinned one, an SSH server that no longer starts at boot), which is what
// --force is for.
func installedOrForced(w io.Writer, names []string, pm string) []string {
	// The executor edits declarations regardless of which binaries are active.
	if flagForce || pm == "nix" {
		return names
	}
	var installed []string
	for _, name := range names {
		if comp.FindByName(name).IsInstalled() {
			installed = append(installed, name)
		} else {
			fmt.Fprintf(w, "%s isn't installed (--force runs its uninstaller anyway).\n", name)
		}
	}
	return installed
}

// uninstallableComponents uses the marker on NixOS so the picker includes
// declarations that have yet to be activated and leaves system config alone.
func uninstallableComponents(pm string) (map[string]bool, error) {
	if pm != "nix" {
		return comp.InstalledSet(), nil
	}
	cfg, err := nixos.LoadConfig()
	if err != nil {
		return nil, err
	}
	names, err := nixos.Declared(cfg)
	if err != nil {
		return nil, err
	}
	declared := make(map[string]bool, len(names))
	for _, name := range names {
		if c := comp.FindByName(name); c != nil && c.Nix != nil {
			declared[name] = true
		}
	}
	return declared, nil
}
