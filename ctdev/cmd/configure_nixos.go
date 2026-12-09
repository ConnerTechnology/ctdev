package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
	"github.com/spf13/cobra"
)

var configureNixOSCmd = &cobra.Command{
	Use:   "nixos",
	Short: "Configure the generated module for NixOS installs",
	Long: "On NixOS only, select the flake checkout, host and generated module used by install and uninstall. " +
		"Import the module for the selected host and track it in Git so the flake can see it when rebuilding. " +
		"You can start with an empty module ({ ... }: { }).",
	Args: cobra.NoArgs,
	RunE: runConfigureNixOS,
}

func init() {
	configureNixOSCmd.Flags().String("flake", "", "directory of the NixOS flake checkout")
	configureNixOSCmd.Flags().String("host", "", "nixosConfigurations entry (defaults to the hostname)")
	configureNixOSCmd.Flags().String("module", "", "path within the checkout (defaults to hosts/{host}/ctdev.nix)")
	configureCmd.AddCommand(configureNixOSCmd)
}

func runConfigureNixOS(cmd *cobra.Command, _ []string) error {
	out := cmd.OutOrStdout()
	if flagConfigShow {
		cfg, err := nixos.LoadConfig()
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(cfg)
	}

	flake, _ := cmd.Flags().GetString("flake")
	host, _ := cmd.Flags().GetString("host")
	module, _ := cmd.Flags().GetString("module")
	cfg := nixos.Config{Flake: flake, Host: host, Module: module}
	if flagDryRun {
		cfg, err := cfg.Resolve()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "[dry-run] Configure %s for NixOS host %s in %s.\n", cfg.Module, cfg.Host, cfg.Flake)
		return nil
	}
	if err := nixos.SaveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintln(out, "Saved NixOS configuration.")
	return nil
}
