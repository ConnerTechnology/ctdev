package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/managed"
	"github.com/spf13/cobra"
)

func addManagedFlags(cmd *cobra.Command) {
	cmd.Long += `

Managed mode requires explicit component names and edits only the selected
TOML file in your checkout. It never installs, uninstalls or commits.
Choose a scope interactively or pass --scope. Batch and non-interactive
runs require --scope and write without a prompt. Use --dry-run to preview.`
	cmd.Example = "  ctdev " + cmd.Name() + " gh --managed catalog.toml --machine example --scope machine --dry-run"
	addManagedBinding(cmd)
	flags := cmd.Flags()
	flags.String("scope", "", "edit this machine only (machine) or an assigned profile (profile:NAME)")
	flags.Bool("platform-only", false, "edit only the section for the catalog machine's platform")
}

func addManagedBinding(cmd *cobra.Command) {
	cmd.Flags().String("managed", "", "managed machine catalog file (defaults to CTDEV_MANAGED)")
	cmd.Flags().String("machine", "", "catalog machine (defaults to CTDEV_MACHINE or the hostname)")
}

// Even empty settings opt in. A missing catalog must never cause a local install.
func managedRequested(cmd *cobra.Command) bool {
	f := cmd.Flags()
	_, catalog := os.LookupEnv("CTDEV_MANAGED")
	_, machine := os.LookupEnv("CTDEV_MACHINE")
	return catalog || machine || f.Changed("managed") || f.Changed("machine") ||
		f.Changed("scope") || f.Changed("platform-only")
}

func managedBinding(cmd *cobra.Command) (string, string, error) {
	f := cmd.Flags()
	path := os.Getenv("CTDEV_MANAGED")
	if f.Changed("managed") {
		path, _ = f.GetString("managed")
	}
	if strings.TrimSpace(path) == "" {
		return "", "", fmt.Errorf("managed mode requires a catalog file via --managed or CTDEV_MANAGED")
	}
	machine, set := os.LookupEnv("CTDEV_MACHINE")
	if f.Changed("machine") {
		machine, _ = f.GetString("machine")
	} else if !set {
		var err error
		machine, err = os.Hostname()
		if err != nil {
			return "", "", err
		}
	}
	if strings.TrimSpace(machine) == "" {
		return "", "", fmt.Errorf("managed mode requires a machine name")
	}
	return path, machine, nil
}

func editManaged(cmd *cobra.Command, names []string, add bool) error {
	if flagForce {
		return fmt.Errorf("--force is unavailable in managed mode")
	}
	if len(names) == 0 {
		return fmt.Errorf("managed mode requires explicit component names")
	}
	path, machine, err := managedBinding(cmd)
	if err != nil {
		return err
	}
	f := cmd.Flags()
	// ACCESSIBLE opts out of TUIs. These are plain line prompts, and an
	// interactive user still needs to confirm before the checkout changes.
	batch := flagBatch || !interactiveTerminal()
	scope, _ := f.GetString("scope")
	if scope == "" && (batch || f.Changed("scope")) {
		return fmt.Errorf("provide --scope machine or --scope profile:NAME")
	}

	catalog, err := managed.Open(path, machine)
	if err != nil {
		return err
	}
	ctx, out := cmdContext(cmd), cmd.OutOrStdout()
	input := bufio.NewScanner(cmd.InOrStdin())
	platformOnly, _ := f.GetBool("platform-only")
	if scope == "" {
		scopes := catalog.Scopes()
		fmt.Fprintf(out, "Where should this change apply for %s?\n", machine)
		for i, name := range scopes {
			if name == "machine" {
				fmt.Fprintf(out, "  %d. This machine only\n", i+1)
				continue
			}
			count := catalog.Consumers(name, platformOnly)
			unit := "machines"
			if count == 1 {
				unit = "machine"
			}
			fmt.Fprintf(out, "  %d. Profile: %s (%d %s)\n", i+1, strings.TrimPrefix(name, "profile:"), count, unit)
		}
		fmt.Fprint(out, "Choice: ")
		line, ok := scanLineCtx(ctx, input)
		if !ok {
			return ctx.Err()
		}
		n, err := strconv.Atoi(line)
		if err != nil || n < 1 || n > len(scopes) {
			return fmt.Errorf("choose a number from 1 to %d", len(scopes))
		}
		scope = scopes[n-1]
	}
	plan, err := catalog.Plan(scope, names, add, platformOnly)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(out, plan.String()); err != nil {
		return err
	}
	if !plan.Changed() || flagDryRun {
		return nil
	}
	if !batch {
		fmt.Fprint(out, "Write this change to the checkout? [y/N] ")
		line, ok := scanLineCtx(ctx, input)
		if !ok || !(strings.EqualFold(line, "y") || strings.EqualFold(line, "yes")) {
			fmt.Fprintln(out, "No changes written.")
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := plan.Write(); err != nil {
		return err
	}
	fmt.Fprintln(out, "Updated the checkout. No changes were applied to any machine.")
	return nil
}
