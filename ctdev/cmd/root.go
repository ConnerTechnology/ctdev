package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sync"
	"syscall"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

var (
	version  string
	repoPath string // set via SetRepoPath at startup

	flagVerbose bool
	flagDryRun  bool
	flagForce   bool
	flagBatch   bool
)

func SetVersion(v string) {
	version = v
}

func SetRepoPath(p string) {
	repoPath = p
}

var rootCmd = &cobra.Command{
	Use:     "ctdev",
	Short:   "Development environment manager",
	Long:    "ctdev manages your development environment — install components, update packages, and configure your system.",
	Version: "",
	// Runtime failures ("2 components failed") aren't usage errors — don't
	// follow them with a page of flags, and let main print the error exactly
	// once. Cobra still prints usage for genuine arg/flag parse errors.
	SilenceUsage:      true,
	SilenceErrors:     true,
	PersistentPreRunE: preRun,
}

func preRun(cmd *cobra.Command, args []string) error {
	if err := guardWindows(cmd, args); err != nil {
		return err
	}
	// Every command that runs brew (install, uninstall, update) needs it on
	// PATH, and a new Mac's shell doesn't put it there.
	sysutil.PutBrewOnPath()
	return nil
}

// windowsCommands are the only commands that run on Windows. ctdev manages
// Linux and macOS machines; the Windows build exists so `ctdev doctor` can
// look at someone else's laptop. Everything that installs or configures refuses
// up front here rather than failing halfway through with a confusing error
// about a missing package manager.
var windowsCommands = map[string]bool{
	"ctdev":      true, // bare `ctdev`, which prints help
	"doctor":     true,
	"help":       true,
	"completion": true,
	"__complete": true,
}

func guardWindows(cmd *cobra.Command, _ []string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	name := topLevelName(cmd)
	if windowsCommands[name] {
		return nil
	}
	return fmt.Errorf("ctdev %s is not supported on Windows — only 'ctdev doctor' runs here", name)
}

// topLevelName returns the name of cmd's outermost ancestor below the root, so
// `ctdev configure gpu` reports "configure". The root itself reports "ctdev".
func topLevelName(cmd *cobra.Command) string {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Parent() == nil || c.Parent().Parent() == nil {
			return c.Name()
		}
	}
	return ""
}

func Execute() error {
	rootCmd.Version = version
	// Strip ANSI styling globally when the user asks (NO_COLOR, no-color.org)
	// or when stdout isn't a terminal — logs and pipes shouldn't collect
	// escape codes.
	if os.Getenv("NO_COLOR") != "" || !term.IsTerminal(os.Stdout.Fd()) {
		styles.Disable()
	}
	defer setupAskpass()()
	setupHomebrewEnv()
	// Unregister the handlers before notifying the command. A second interrupt
	// then terminates the process even when a child is stuck during cleanup.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, signals...)
	defer signal.Stop(interrupt)
	go func() {
		select {
		case <-interrupt:
			signal.Reset(signals...)
			cancel()
		case <-ctx.Done():
		}
	}()
	return rootCmd.ExecuteContext(ctx)
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().BoolVarP(&flagDryRun, "dry-run", "n", false, "preview changes without applying")
	rootCmd.PersistentFlags().BoolVarP(&flagForce, "force", "f", false, "force re-run install scripts, or uninstall what isn't detected as installed")
	rootCmd.PersistentFlags().BoolVar(&flagBatch, "batch", false, "non-interactive mode")
}

// sudoPlan decides what ensureSudo should do for a given access level. Split out
// as a pure function because ensureSudo itself shells out and can't be tested.
// An empty warn with needPrompt false means "nothing to do, we already have
// root".
func sudoPlan(access sysutil.SudoAccess, batch bool) (needPrompt bool, warn string) {
	switch access {
	case sysutil.AlreadyRoot, sysutil.SudoCached:
		return false, ""
	case sysutil.SudoUnavailable:
		return false, "sudo is unavailable here"
	}
	// SudoNeedsPassword: only a terminal can supply one.
	if batch {
		return false, "no terminal to enter a sudo password on"
	}
	return true, ""
}

// ensureSudo caches sudo credentials before starting a TUI: commands that shell
// out through sudo would otherwise prompt on /dev/tty while Bubble Tea holds the
// terminal in raw mode, and hang. Callers gate it on work that will actually use
// root — see component.InstallNeedsRoot and updateNeedsRoot.
//
// This matters just as much on macOS as on Linux: Homebrew shells out to sudo
// itself for casks that ship a pkg payload or a system extension, so a cask
// install with no cached credential hangs exactly the same way.
//
// Reaching root is best-effort. When we already are root, when there is no sudo
// to run, when the environment forbids escalation (a container started with
// no-new-privileges), or when nothing can type a password, it warns and returns
// nil: whatever genuinely needs root then fails with its own error, instead of
// ctdev refusing to do the part of the run that never needed it. Only a prompt
// the user fails or cancels is an error.
func ensureSudo(ctx context.Context) error {
	return ensureSudoFor(ctx, "Anything that needs it ("+rootHint()+") will report a failure.")
}

// ensureSudoFor is ensureSudo with the consequence named by the caller. What
// unreachable root actually costs differs by command, and the install-shaped
// default is wrong in doctor: nothing there fails, a few checks report Skipped
// and say why. A warning that predicts the wrong outcome is the same defect as
// a skip that names a command the operator cannot run.
func ensureSudoFor(ctx context.Context, consequence string) error {
	access := sysutil.CheckSudoAccess(ctx)
	needPrompt, warn := sudoPlan(access, isBatchMode())
	if warn != "" {
		warnNoRoot(warn, consequence)
		return nil
	}
	if !needPrompt {
		// Already cached — but it can still expire mid-run, so keep it warm.
		if access == sysutil.SudoCached {
			startSudoKeepalive(ctx)
		}
		return nil
	}

	fmt.Println("Some steps require sudo. Please enter your password:")
	cmd := exec.Command("sudo", "-v")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	startSudoKeepalive(ctx)
	return nil
}

// sudoKeepaliveOnce guards the refresher so the 17 ensureSudo call sites can't
// start a herd of goroutines. The keepalive lives for the process, which for a
// short-lived CLI is the whole run.
var sudoKeepaliveOnce sync.Once

func startSudoKeepalive(ctx context.Context) {
	sudoKeepaliveOnce.Do(func() { sysutil.KeepSudoAlive(ctx) })
}

// rootHint names the things that need root on this OS, for the warning below.
func rootHint() string {
	if runtime.GOOS == "darwin" {
		return "packages, /usr/local, casks that install a system extension"
	}
	return "packages, /usr/local, systemd"
}

func warnNoRoot(reason, consequence string) {
	fmt.Println(styles.Warning.Render("Continuing without root: " + reason + "."))
	fmt.Println(styles.Dimmed.Render("  " + consequence))
}

// resetTerminal cleans up escape sequences that Bubble Tea v2 may leak on exit
// (kitty keyboard protocol and synchronized output queries).
// It also drains any pending DECRPM responses from stdin so they don't leak
// into the shell prompt after ctdev exits.
func resetTerminal() {
	fmt.Print("\033[?2026l\033[?2027l")
	drainStdin()
}

// drainStdin is implemented per-platform in drain_linux.go and drain_darwin.go.

func isBatchMode() bool {
	// ACCESSIBLE selects the plain, line-by-line path for screen readers.
	return flagBatch || os.Getenv("ACCESSIBLE") != "" || !interactiveTerminal()
}

var interactiveTerminal = func() bool {
	// A TUI needs a terminal on both ends: prompts read stdin, and alt-screen
	// escape sequences would garble a piped/redirected stdout (`ctdev … | tee`).
	if !term.IsTerminal(os.Stdout.Fd()) {
		return false
	}
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
