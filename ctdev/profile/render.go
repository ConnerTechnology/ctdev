package profile

import (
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
	names := make([]string, len(result.Components))
	for i, entry := range result.Components {
		names[i] = entry.Name
	}
	return nixos.RenderProfile(names, func(name string) *nixos.Decl {
		return component.FindByName(name).Nix
	}, username)
}
