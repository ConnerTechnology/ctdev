package sysutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// brewBinDirs are where Homebrew's installer puts brew: Apple silicon, then Intel.
var brewBinDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// PutBrewOnPath adds Homebrew's bin directory to this process's PATH when brew
// is installed but not on it, and reports whether brew is now on PATH. Homebrew's
// installer edits no shell file, so on a new Mac ctdev starts from a shell
// without brew until the zsh component deploys its `brew shellenv` line, and
// every brew call failed with "executable file not found in $PATH".
func PutBrewOnPath() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	return putOnPath("brew", brewBinDirs)
}

// putOnPath prepends the first of dirs that holds an executable name to PATH,
// unless name is already on PATH, and reports whether it is now.
func putOnPath(name string, dirs []string) bool {
	if CommandExists(name) {
		return true
	}
	for _, dir := range dirs {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && fi.Mode()&0o111 != 0 {
			os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			return true
		}
	}
	return false
}

// CommandLineToolsInstalled reports whether Apple's command line developer tools
// (git, make, clang) are in place. Until they are, /usr/bin/git is a stub that
// opens Apple's install dialog and fails.
func CommandLineToolsInstalled(ctx context.Context) bool {
	return exec.CommandContext(ctx, "xcode-select", "-p").Run() == nil
}

// InstallHomebrew runs Homebrew's official installer unattended. It installs the
// Command Line Tools first when they are missing, headlessly through
// softwareupdate. It escalates with `sudo -n`, so the caller caches a sudo
// credential first. With no terminal on stdin it never waits for a keypress.
func InstallHomebrew(ctx context.Context, o Opts) error {
	err := RunEnv(ctx, o, []string{"NONINTERACTIVE=1"}, "/bin/bash", "-c",
		`/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"`)
	if err != nil || o.DryRun {
		return err
	}
	if !PutBrewOnPath() {
		return fmt.Errorf("brew is not in %v after Homebrew's installer finished", brewBinDirs)
	}
	return nil
}
