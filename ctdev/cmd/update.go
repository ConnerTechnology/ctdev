package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/checklist"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/spf13/cobra"
)

var (
	flagYes         bool
	flagCheck       bool
	flagRefreshKeys bool
	flagNoRefresh   bool
)

var updateCmd = &cobra.Command{
	Use:   "update [component...]",
	Short: "Update system packages and components",
	Long: "Check for and install available updates across system packages, components, and runtimes.\n\n" +
		"Positional component names only narrow which APT keys --refresh-keys refreshes " +
		"(e.g. 'ctdev update --refresh-keys vscode'); they don't filter the update scan.\n\n" +
		"With --managed or CTDEV_MANAGED, fetch the approved NixOS profile from origin/main.\n" +
		"Select the profile to record a local request only. No commands are sent to the host.\n" +
		"Non-interactive managed runs preview only unless you pass --yes.\n" +
		"--check and --dry-run preview only. They use cached package indexes and tool\n" +
		"tracking refs. Profile checks always require a reachable origin/main.",
	Example: "  ctdev update --managed catalog.toml --machine example --profile-only --check",
	RunE:    runUpdate,
}

func init() {
	addManagedBinding(updateCmd)
	updateCmd.Flags().Bool("profile-only", false, "check only the managed profile, skipping package and runtime scans")
	updateCmd.Flags().BoolVarP(&flagYes, "yes", "y", false, "select all updates, including a pending host activation request")
	updateCmd.Flags().BoolVar(&flagCheck, "check", false, "preview updates and exit nonzero if a source fails to check")
	updateCmd.Flags().BoolVar(&flagRefreshKeys, "refresh-keys", false, "refresh APT GPG keys before updating")
	updateCmd.Flags().BoolVar(&flagNoRefresh, "no-refresh", false, "skip refreshing the package index (APT / Homebrew) before scanning")
	rootCmd.AddCommand(updateCmd)
}

// shouldRefreshKeys decides whether to run the (write-performing) APT key
// refresh. --check is read-only so it must suppress refresh even when the
// user also passed --refresh-keys.
func shouldRefreshKeys(refreshKeys, check bool) bool {
	return refreshKeys && !check
}

func runUpdate(cmd *cobra.Command, args []string) error {
	ctx, out := cmdContext(cmd), cmd.OutOrStdout()
	profileOnly, _ := cmd.Flags().GetBool("profile-only")
	u, err := inspectProfile(cmd)
	if err != nil {
		return err
	}
	preview := flagCheck || flagDryRun || (u != nil && isBatchMode() && !flagYes)
	var items []checklist.UpdateItem
	var scanErr error
	if !profileOnly {
		if shouldRefreshKeys(flagRefreshKeys, preview) {
			fmt.Fprintln(out, styles.Dimmed.Render("Refreshing APT GPG keys..."))
			refreshAPTKeys(ctx, args)
		}
		var refreshErr error
		if !preview {
			refreshErr = errors.Join(refreshAptIndex(ctx), refreshBrew(ctx))
		}
		items, scanErr = scanAll(ctx, preview, protectedComponents(u))
		scanErr = errors.Join(refreshErr, scanErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if u != nil {
		if len(u.Changes) != 0 {
			items = append([]checklist.UpdateItem{profileItem(u)}, items...)
		} else {
			fmt.Fprintf(out, "Managed profile verified for %s. Selection matches origin/main at %s.\n", u.Machine, u.Revision)
			if u.HostRevision != "" && u.HostRevision != u.Revision {
				fmt.Fprintf(out, "Host receipt from %s.\n", u.HostRevision)
			}
		}
	}
	if len(items) == 0 {
		if u != nil && !preview && scanErr == nil {
			if _, err := handleProfileSelection(ctx, out, u, nil); err != nil {
				return err
			}
		}
		if scanErr == nil && !profileOnly {
			fmt.Fprintln(out, styles.Success.Render("Everything is up to date."))
		}
		return scanErr
	}
	if preview || (u != nil && scanErr != nil) {
		printUpdateList(out, items)
		if u != nil && len(u.Changes) != 0 {
			fmt.Fprintln(out, u.Instructions())
			fmt.Fprintln(out, "Preview only. Use interactive update or --profile-only --yes to record a local request.")
		}
		return scanErr
	}
	if scanErr != nil {
		fmt.Println(styles.Warning.Render("Scan incomplete. Continuing with the updates found."))
	}

	var selected []checklist.UpdateItem
	if isBatchMode() || flagYes {
		if u != nil && len(u.Changes) != 0 {
			fmt.Fprintln(out, strings.Join(u.Changes, "\n"))
		}
		selected = items
	} else {
		m := checklist.New(items)
		p := tea.NewProgram(&m)
		result, err := p.Run()
		resetTerminal()
		if err != nil {
			return errors.Join(scanErr, err)
		}
		checkResult := result.(*checklist.Model).GetResult()
		if checkResult.Quit {
			return scanErr
		}
		selected = checkResult.Selected
	}

	if u != nil {
		selected, err = handleProfileSelection(ctx, out, u, selected)
		if err != nil {
			return err
		}
	}
	if len(selected) == 0 {
		return scanErr
	}
	if updateNeedsRoot(selected) {
		if err := ensureSudo(ctx); err != nil {
			return errors.Join(scanErr, fmt.Errorf("sudo required for updates: %w", err))
		}
	}

	return errors.Join(scanErr, executeUpdates(ctx, selected))
}

// updateNeedsRoot reports whether applying these items will shell out as root,
// mirroring component.InstallNeedsRoot. It gates the up-front password prompt so
// a Mac upgrading only Homebrew formulae — which land in the brew prefix and
// never touch root — isn't asked for one.
//
// The classification tracks what buildUpdateSteps actually runs, not what the
// source "feels" like:
//   - apt shells out through SudoRun.
//   - brew formulae don't, but casks do: Homebrew escalates internally for pkg
//     payloads and system extensions.
//   - among the runtimes only go is privileged (replaces /usr/local/go);
//     bun, rbenv and pyenv all stay inside $HOME.
//   - the cli tools resolve their destination at run time via `which` and fall
//     back to /usr/local/bin, so assume root. The exceptions are tlaplus
//     and zed, which stay inside $HOME.
//   - docker stacks can rebuild through `sudo docker compose`.
//   - the ctdev self-update replaces the binary where it lives, so it needs
//     root only when that directory (say /usr/local/bin) isn't writable.
//
// flatpak, npm and the git clones (oh-my-zsh, nodenv) run unprivileged.
func updateNeedsRoot(items []checklist.UpdateItem) bool {
	for _, item := range items {
		switch item.Source {
		case "apt", "brew-cask", "docker":
			return true
		case "cli":
			if item.Name != "tlaplus" && item.Name != "zed" {
				return true
			}
		case "ctdev":
			if selfUpdateNeedsRoot() {
				return true
			}
		case "runtime":
			if item.Name == "go" {
				return true
			}
		}
	}
	return false
}

// refreshAptIndex runs `apt-get update` before scanning so the upgradable list
// is accurate. It is a no-op on non-apt systems, in dry-run, or when
// --no-refresh is passed. A failed refresh leaves the existing index available
// to scan, and the caller reports the incomplete result.
func refreshAptIndex(ctx context.Context) error {
	if _, err := exec.LookPath("apt-get"); err != nil {
		return nil
	}
	if flagDryRun || flagNoRefresh {
		return nil
	}
	fmt.Println(styles.Dimmed.Render("Refreshing APT package index..."))
	if err := ensureSudo(ctx); err != nil {
		return fmt.Errorf("APT index refresh requires sudo: %w", err)
	}
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: flagDryRun}
	if err := sysutil.APTUpdate(ctx, o); err != nil {
		return fmt.Errorf("APT index refresh failed, results may be stale: %w", err)
	}
	return nil
}

// shouldRefreshBrew decides whether to refresh Homebrew's catalog before
// scanning. Mirrors shouldRefreshKeys: --dry-run and --no-refresh suppress it.
func shouldRefreshBrew(dryRun, noRefresh bool) bool {
	return !dryRun && !noRefresh
}

// refreshBrew runs `brew update` before scanning, the Homebrew counterpart to
// refreshAptIndex. ctdev sets HOMEBREW_NO_AUTO_UPDATE so brew never decides to
// refresh itself in the middle of a step; that makes an explicit refresh here
// necessary, or `brew outdated` would answer from an arbitrarily stale catalog
// and report "everything is up to date" while upgrades were pending.
//
// The caller can still scan the cached catalog if this fails.
func refreshBrew(ctx context.Context) error {
	if _, err := exec.LookPath("brew"); err != nil {
		return nil
	}
	if !shouldRefreshBrew(flagDryRun, flagNoRefresh) {
		return nil
	}
	fmt.Println(styles.Dimmed.Render("Refreshing Homebrew catalog..."))
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: flagDryRun}
	if err := sysutil.Run(ctx, o, "brew", "update", "--quiet"); err != nil {
		return fmt.Errorf("brew update failed, results may be stale: %w", err)
	}
	return nil
}

func printUpdateList(out io.Writer, items []checklist.UpdateItem) {
	headerStyle := styles.Header.Bold(styles.Colored())
	labelStyle := styles.Label(30)
	valueStyle := styles.Value

	currentSource := ""
	for _, item := range items {
		if item.Source != currentSource {
			currentSource = item.Source
			fmt.Fprintf(out, "\n%s\n", headerStyle.Render(strings.ToUpper(currentSource)+":"))
		}
		if item.Source == "profile" {
			fmt.Fprintf(out, "  %s %s\n  %s\n", item.Name, item.NewVer, strings.ReplaceAll(item.Details, "\n", "\n  "))
			continue
		}
		line := fmt.Sprintf("  %s %s", labelStyle.Render(item.Name), valueStyle.Render(item.CurrentVer+" → "+item.NewVer))
		if item.IsMajor {
			line += " " + styles.Warning.Render("[MAJOR]")
		}
		if item.IsKernel {
			line += " " + styles.Warning.Render("[KERNEL]")
		}
		fmt.Fprintln(out, line)
	}
	unit := "updates"
	if len(items) == 1 {
		unit = "update"
	}
	fmt.Fprintf(out, "\n%s\n", styles.Success.Render(fmt.Sprintf("%d %s available", len(items), unit)))
}

func itemNames(items []checklist.UpdateItem) []string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
	}
	return names
}

// aptKeyRefresher describes one third-party APT repository whose signing key
// ctdev can re-download. KeyringPath is what this repo's installer writes and
// is only the fallback: the key is refreshed into whatever keyring the source
// files on disk actually name for RepoURL, because vendors rewrite those files
// themselves (vscode's package migrates vscode.list to a .sources file naming
// microsoft.gpg; GitHub's install instructions use /etc/apt/keyrings). Writing
// only the installer's path on such a machine leaves APT reading the stale key.
// aptKeyRefresher is an alias for component.APTRepoKey so update --refresh-keys
// and the component installers share a single source of truth for keyring paths
// and repo URLs.
type aptKeyRefresher = component.APTRepoKey

var aptKeyRefreshers = component.APTRepoKeys

const aptSourcesDir = "/etc/apt/sources.list.d"

func refreshAPTKeys(ctx context.Context, components []string) {
	if _, err := exec.LookPath("apt"); err != nil {
		return
	}
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: flagDryRun}
	targets := aptKeyRefreshers
	if len(components) > 0 {
		targets = make(map[string]aptKeyRefresher)
		for _, name := range components {
			if r, ok := aptKeyRefreshers[name]; ok {
				targets[name] = r
			}
		}
	}
	for name, r := range targets {
		for _, keyring := range aptKeyringTargets(aptSourcesDir, r) {
			fmt.Println(styles.Dimmed.Render(fmt.Sprintf("  Refreshing %s key → %s", name, keyring)))
			if err := sysutil.AddAPTKeyring(ctx, o, r.KeyURL, keyring); err != nil {
				fmt.Printf("  %s\n", styles.Warning.Render(fmt.Sprintf("Warning: %s key refresh failed: %v", name, err)))
			}
		}
	}
}

// aptKeyringTargets returns the keyrings to refresh for one repo: every
// signed-by path a source file names for it, or the installer's own path when
// no source file references the repo at all.
func aptKeyringTargets(sourcesDir string, r aptKeyRefresher) []string {
	if paths := aptSignedByPaths(sourcesDir, r.RepoURL); len(paths) > 0 {
		return paths
	}
	return []string{r.KeyringPath}
}

// aptSignedByPaths scans every .list and .sources file in sourcesDir and
// returns, sorted and deduplicated, the signed-by keyring paths of entries
// whose URI starts with repoURL. Commented-out lines are ignored, as is a
// deb822 Signed-By that embeds the key inline instead of naming a file.
func aptSignedByPaths(sourcesDir, repoURL string) []string {
	entries, err := os.ReadDir(sourcesDir)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(sourcesDir, e.Name()))
		if err != nil {
			continue
		}
		var found []string
		switch filepath.Ext(e.Name()) {
		case ".list":
			found = oneLineSignedBy(string(data), repoURL)
		case ".sources":
			found = deb822SignedBy(string(data), repoURL)
		}
		for _, p := range found {
			seen[p] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// oneLineSignedBy handles the classic format:
//
//	deb [arch=amd64 signed-by=/path.gpg] https://host/repo suite component
func oneLineSignedBy(content, repoURL string) []string {
	var paths []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "deb ") && !strings.HasPrefix(line, "deb-src ") {
			continue
		}
		lb, rb := strings.Index(line, "["), strings.Index(line, "]")
		if lb < 0 || rb < lb {
			continue
		}
		rest := strings.Fields(line[rb+1:])
		if len(rest) == 0 || !strings.HasPrefix(rest[0], repoURL) {
			continue
		}
		for _, opt := range strings.Fields(line[lb+1 : rb]) {
			if p, ok := strings.CutPrefix(opt, "signed-by="); ok && strings.HasPrefix(p, "/") {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// deb822SignedBy handles the stanza format: blank-line-separated blocks of
// "Field: value" lines, where URIs may list several and Signed-By may hold an
// inline key on continuation lines rather than a path.
func deb822SignedBy(content, repoURL string) []string {
	var paths []string
	for _, stanza := range strings.Split(content, "\n\n") {
		var matches bool
		var signedBy string
		for _, line := range strings.Split(stanza, "\n") {
			field, value, ok := strings.Cut(line, ":")
			if !ok || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") {
				continue
			}
			value = strings.TrimSpace(value)
			switch strings.ToLower(field) {
			case "uris":
				for _, uri := range strings.Fields(value) {
					if strings.HasPrefix(uri, repoURL) {
						matches = true
					}
				}
			case "signed-by":
				signedBy = value
			}
		}
		if matches && strings.HasPrefix(signedBy, "/") {
			paths = append(paths, signedBy)
		}
	}
	return paths
}
