package nixos

import (
	"context"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// RebuildArgs returns the command that activates a configuration for the
// current boot without changing the boot default.
func RebuildArgs(cfg Config) []string {
	return []string{"nixos-rebuild", "test", "--flake", cfg.Flake + "#" + cfg.Host}
}

// Rebuild activates the edited module after the progress UI releases the terminal.
func Rebuild(ctx context.Context, o sysutil.Opts, cfg Config) error {
	args := RebuildArgs(cfg)
	return sysutil.SudoRun(ctx, o, args[0], args[1:]...)
}

// TestCommand is the shell command to run later if the test rebuild is deferred.
func TestCommand(cfg Config) string {
	return printCommand(RebuildArgs(cfg))
}

// SwitchCommand is the permanent rebuild to run from the merged configuration.
func SwitchCommand(cfg Config) string {
	args := RebuildArgs(cfg)
	args[1] = "switch"
	return printCommand(args)
}

func printCommand(args []string) string {
	// Quote the flake reference for paths with spaces and shells where # is
	// special inside a word, such as zsh with EXTENDED_GLOB.
	last := len(args) - 1
	args[last] = "'" + strings.ReplaceAll(args[last], "'", "'\\''") + "'"
	return "sudo " + strings.Join(args, " ")
}
