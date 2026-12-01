package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// ensureMacOSPrerequisites puts Homebrew and the Command Line Tools in place
// before a macOS install, the way apt is simply there on Linux. Every macOS
// component installs through brew or git, and a new Mac has neither: brew calls
// failed with "executable file not found" and git opened Apple's install dialog
// and failed. This runs before the progress screen, which can show neither a
// password prompt nor a wait on that dialog.
func ensureMacOSPrerequisites(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: flagDryRun}
	var brewErr error
	if !sysutil.PutBrewOnPath() {
		fmt.Println("Installing Homebrew...")
		if !flagDryRun {
			if err := ensureSudo(ctx); err != nil {
				return fmt.Errorf("sudo required to install Homebrew: %w", err)
			}
		}
		brewErr = sysutil.InstallHomebrew(ctx, o)
	}
	if flagDryRun {
		return nil
	}
	if !sysutil.CommandLineToolsInstalled(ctx) {
		if err := waitForCommandLineTools(ctx); err != nil {
			return err
		}
		// Homebrew's installer stops when it can't install the tools itself, so
		// now that they are here it gets a second run.
		if brewErr != nil {
			brewErr = sysutil.InstallHomebrew(ctx, o)
		}
	}
	if brewErr != nil {
		return fmt.Errorf("install Homebrew: %w", brewErr)
	}
	return nil
}

// waitForCommandLineTools opens Apple's Command Line Tools dialog and waits for
// the person at the Mac to finish it, so the install carries on instead of failing.
func waitForCommandLineTools(ctx context.Context) error {
	if isBatchMode() {
		return errors.New("the Command Line Tools are not installed: run 'xcode-select --install', finish the dialog, then run this again")
	}
	// It exits non-zero when the dialog is already open from an earlier run,
	// which is fine: the wait below is for that same install.
	_ = exec.CommandContext(ctx, "xcode-select", "--install").Run()
	fmt.Println("Click Install in the Command Line Tools dialog that just opened.")
	fmt.Println("ctdev continues once they are installed. Press Ctrl-C to stop.")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	if err := waitUntil(ctx, ticker.C, func() bool { return sysutil.CommandLineToolsInstalled(ctx) }); err != nil {
		return err
	}
	fmt.Println("Command Line Tools installed.")
	return nil
}

// waitUntil returns nil once done reports true, checking again at each tick, or
// ctx's error if ctx ends first.
func waitUntil(ctx context.Context, tick <-chan time.Time, done func() bool) error {
	for !done() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick:
		}
	}
	return nil
}
