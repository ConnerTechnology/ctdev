package cmd

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/managed"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/checklist"
	"github.com/spf13/cobra"
)

// Keep receipt writes behind the explicit choice. Tests supply a local
// inspection and callbacks without needing a NixOS host or a live remote.
type profileUpdate struct {
	*managed.Update
	request     func(context.Context) error
	deferUpdate func() error
}

var loadProfileUpdate = func(ctx context.Context, path, machine string) (*profileUpdate, error) {
	u, err := managed.InspectUpdate(ctx, path, machine)
	if err != nil {
		return nil, err
	}
	return &profileUpdate{u, u.Request, u.Defer}, nil
}

func inspectProfile(cmd *cobra.Command) (*profileUpdate, error) {
	if !cmd.Flags().Changed("profile-only") && !managedRequested(cmd) {
		return nil, nil
	}
	path, machine, err := managedBinding(cmd)
	if err != nil {
		return nil, err
	}
	u, err := loadProfileUpdate(cmdContext(cmd), path, machine)
	if err != nil {
		return nil, fmt.Errorf("check managed profile: %w", err)
	}
	return u, nil
}

// The installed system may also pin tools outside the profile. Never try
// to overwrite store binaries through a direct release or toolchain update.
func protectedComponents(u *profileUpdate) map[string]bool {
	if u == nil {
		return nil
	}
	owned := make(map[string]bool)
	for _, name := range u.Protected {
		owned[name] = true
	}
	for cask, name := range managedCasks {
		if owned[name] {
			owned[cask] = true
		}
	}
	if owned["zsh"] {
		owned["oh-my-zsh"] = true
	}
	if owned["zed"] {
		owned["dev.zed.Zed"] = true
	}
	if dir, err := selfInstallDir(); err != nil || strings.HasPrefix(dir, "/nix/store/") {
		owned["ctdev"] = true
	}
	for _, name := range []string{"go", "helm", "kubectl", "terraform"} {
		if path, err := exec.LookPath(name); err == nil {
			if dst, err := filepath.EvalSymlinks(path); err != nil || strings.HasPrefix(dst, "/nix/store/") {
				owned[name] = true
			}
		}
	}
	return owned
}

func profileItem(u *profileUpdate) checklist.UpdateItem {
	return checklist.UpdateItem{
		Source: "profile", Name: "Record local request", NewVer: u.Machine + " @ " + u.Revision,
		Details: strings.Join(u.Changes, "\n"),
	}
}

// Only ordinary updates may reach the local installers or sudo checks.
func handleProfileSelection(ctx context.Context, out io.Writer, u *profileUpdate, selected []checklist.UpdateItem) ([]checklist.UpdateItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	isProfile := func(item checklist.UpdateItem) bool { return item.Source == "profile" }
	if len(u.Changes) > 0 && !slices.ContainsFunc(selected, isProfile) {
		if err := u.deferUpdate(); err != nil {
			return nil, err
		}
		fmt.Fprintf(out, "Deferred managed profile for %s at %s.\n", u.Machine, u.Revision)
		return selected, nil
	}
	if err := u.request(ctx); err != nil {
		return nil, fmt.Errorf("record managed update: %w", err)
	}
	if len(u.Changes) > 0 {
		fmt.Fprintln(out, "Request recorded locally. Activation is pending. No commands sent to the host.")
		fmt.Fprintln(out, u.Instructions())
	}
	return slices.DeleteFunc(selected, isProfile), nil
}
