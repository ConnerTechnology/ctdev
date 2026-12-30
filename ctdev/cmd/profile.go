package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(newProfileCmd())
}

func newProfileCmd() *cobra.Command {
	group := &cobra.Command{Use: "profile", Short: "Inspect and render declarative component profiles"}
	var target, profilesDir string
	var asJSON bool
	resolve := &cobra.Command{
		Use:   "resolve ASSIGNMENT.toml [ASSIGNMENT.toml...]",
		Short: "List the components a target requires and why",
		Long: `Combine the given TOML assignments and their profiles for one target.
This reads local files only. It does not inspect or change the target machine.

An assignment can list profiles = ["development"] and components = ["gh"].
Each name refers to a file such as development.toml in --profiles-dir.
Names start with a lowercase ASCII letter or digit and can also contain
hyphens and underscores. Only assignments can reference profiles.
Both file types can add components under [nixos] or [macos].

Each component appears once, with direct sources and the components that
require it. An unsupported component or dependency fails the entire request.`,
		Example: "  ctdev profile resolve --target nixos --profiles-dir profiles ctdev.toml home.ctdev.toml\n" +
			"  ctdev profile resolve --target macos --profiles-dir profiles --json laptop.toml",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if profilesDir == "" {
				return fmt.Errorf("--profiles-dir must name a directory")
			}
			result, err := profile.Resolve(target, profilesDir, args)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(result)
			}
			var text strings.Builder
			fmt.Fprintf(&text, "Target %s\nComponents %d\n", result.Target, len(result.Components))
			for _, entry := range result.Components {
				fmt.Fprintln(&text, entry.Name)
				for _, source := range entry.Sources {
					fmt.Fprintf(&text, "  from %q\n", source)
				}
				if len(entry.RequiredBy) != 0 {
					fmt.Fprintf(&text, "  required by %s\n", strings.Join(entry.RequiredBy, ", "))
				}
			}
			_, err = io.WriteString(out, text.String())
			return err
		},
	}
	resolve.Flags().StringVar(&target, "target", "", "target platform (nixos or macos)")
	resolve.Flags().StringVar(&profilesDir, "profiles-dir", "", "directory containing shared profile files")
	resolve.Flags().BoolVar(&asJSON, "json", false, "print the resolved components and their sources as JSON")
	_ = resolve.MarkFlagRequired("target")
	_ = resolve.MarkFlagRequired("profiles-dir")
	group.AddCommand(resolve, newProfileRenderCmd())
	return group
}

func newProfileRenderCmd() *cobra.Command {
	var target, username, profilesDir string
	render := &cobra.Command{
		Use:   "render ASSIGNMENT.toml [ASSIGNMENT.toml...]",
		Short: "Print a NixOS module for the selected components",
		Long: `Resolve the same local TOML files as ctdev profile resolve and write
the complete NixOS module to stdout. The login comes from --user, even when
rendering for another machine. It must start with a lowercase ASCII letter
or underscore and contain only lowercase letters, digits, underscores or hyphens.

The command does not install components, edit files or activate the system.
Validation errors leave stdout empty.`,
		Example: "  ctdev profile render --target nixos --user example --profiles-dir profiles workstation.toml",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if target != "nixos" {
				return fmt.Errorf("profile render requires --target nixos")
			}
			if profilesDir == "" {
				return fmt.Errorf("--profiles-dir must name a directory")
			}
			module, err := profile.RenderNixOS(profilesDir, args, username)
			if err != nil {
				return err
			}
			_, err = io.WriteString(cmd.OutOrStdout(), module)
			return err
		},
	}
	render.Flags().StringVar(&target, "target", "", "target platform (nixos only)")
	render.Flags().StringVar(&username, "user", "", "login name on the target system")
	render.Flags().StringVar(&profilesDir, "profiles-dir", "", "directory containing shared profile files")
	_ = render.MarkFlagRequired("target")
	_ = render.MarkFlagRequired("user")
	_ = render.MarkFlagRequired("profiles-dir")
	return render
}
