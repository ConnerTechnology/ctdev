package profile

import (
	"fmt"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/ConnerTechnology/ctdev/ctdev/nixos"
)

// RenderNixOS resolves all assignments before producing a module for username.
// The registry supplies every Nix expression, so the output is independent of
// assignment paths, the caller's login and the machine running ctdev.
func RenderNixOS(profilesDir string, assignments []string, username string) (string, error) {
	result, err := Resolve("nixos", profilesDir, assignments)
	if err != nil {
		return "", err
	}
	return result.RenderNixOS(username)
}

// RenderNixOS renders the already resolved selection without rereading inputs.
func (result Result) RenderNixOS(username string) (string, error) {
	if result.Target != "nixos" {
		return "", fmt.Errorf("cannot render target %q as NixOS", result.Target)
	}
	names := make([]string, len(result.Components))
	for i, entry := range result.Components {
		names[i] = entry.Name
	}
	return nixos.RenderProfile(names, func(name string) *nixos.Decl {
		if c := component.FindByName(name); c != nil {
			return c.Nix
		}
		return nil
	}, username)
}
