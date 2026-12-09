package cmd

import (
	"context"
	"fmt"
	"os"

	comp "github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

type nixosRun struct {
	diffs     []string
	rebuild   *nixos.Config
	cancelled bool
}

func (r *nixosRun) record(result comp.ExecResult) {
	if r == nil {
		return
	}
	if result.NixChange.Changed {
		r.diffs = append(r.diffs, result.NixChange.Diff)
	}
	if result.NeedsRebuild {
		r.rebuild = &result.NixConfig
	}
}

// finish replays diffs in scrollback, then offers a single rebuild with the
// terminal free for sudo. The batch dry-run already streamed its diffs.
func (r *nixosRun) finish(ctx context.Context, batch bool) error {
	if !batch || !flagDryRun {
		for _, diff := range r.diffs {
			fmt.Print(diff)
		}
	}
	if r.rebuild == nil || flagDryRun {
		return nil
	}
	cfg := *r.rebuild
	test := nixos.TestCommand(cfg)
	defer fmt.Printf("The change becomes permanent after it is committed to the config repo and you run `%s` from the merged commit.\n", nixos.SwitchCommand(cfg))

	if !batch && !r.cancelled && ctx.Err() == nil {
		yes, err := promptYesNoCtx(ctx, fmt.Sprintf("Rebuild now? This runs `%s` and activates the change until the next reboot.", test), false)
		if err == nil && yes {
			err := nixos.Rebuild(ctx, sysutil.Opts{Stdout: os.Stdout, Stdin: os.Stdin}, cfg)
			if err != nil {
				fmt.Printf("To retry the rebuild, run\n  %s\n", test)
			}
			return err
		}
	}
	fmt.Printf("To rebuild later, run\n  %s\n", test)
	return nil
}
