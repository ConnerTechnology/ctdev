package managed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
)

const exampleSystem = "/nix/store/00000000000000000000000000000000-nixos-system-example"

func selection(names ...string) Approved {
	a := Approved{Target: "nixos", Revision: strings.Repeat("b", 40)}
	for _, name := range names {
		a.Components = append(a.Components, profile.Entry{Name: name, Sources: []string{"profile:tools"}})
	}
	return a
}
func exampleReceipt(t *testing.T, a Approved) string {
	t.Helper()
	rendered, err := a.RenderNixOS("example")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Repeat("a", 40) + "\nexample\n" + exampleSystem + "\n" + rendered
}

func TestCompareManagedGenerations(t *testing.T) {
	desired := selection("gh", "zed")
	installed := func(_ string, n string) bool { return n == "gh" }
	u, err := compare(desired, "example", "example", exampleSystem, "", installed)
	if err != nil || !slices.Equal(u.Changes, []string{"Establish the first verified host baseline", "Adopt existing gh (profile:tools)", "Add zed (profile:tools)"}) {
		t.Fatal(u, err)
	}
	receipt := exampleReceipt(t, selection("gh", "zsh"))
	u, err = compare(desired, "example", "example", exampleSystem, receipt, installed)
	if err != nil || !slices.Equal(u.Changes, []string{"Add zed (profile:tools)", "Remove zsh from the managed profile"}) || !slices.Equal(u.Protected, []string{"gh", "zed", "zsh"}) {
		t.Fatal(u, err)
	}
	u, err = compare(desired, "example", "example", exampleSystem, exampleReceipt(t, desired), installed)
	if err != nil || !slices.Equal(u.Changes, []string{"Drift: missing zed"}) {
		t.Fatal(u, err)
	}
	// Unrelated commits must not trigger a rebuild.
	u, err = compare(selection("gh"), "example", "example", exampleSystem, exampleReceipt(t, selection("gh")), installed)
	if err != nil || len(u.Changes) != 0 {
		t.Fatal(u, err)
	}
	u, err = compare(selection("zsh"), "example", "example", exampleSystem, exampleReceipt(t, selection("zsh"))+"# previous settings\n", func(string, string) bool { return true })
	if err != nil || !slices.Equal(u.Changes, []string{"Rendered NixOS settings changed"}) {
		t.Fatal(u, err)
	}
}

func TestMismatchedReceipts(t *testing.T) {
	a := selection("gh")
	good := exampleReceipt(t, a)
	for _, bad := range []string{"broken", good[1:], strings.Replace(good, "example", "another", 1), strings.Replace(good, exampleSystem, exampleSystem+"-old", 1), strings.Replace(good, "# ctdev-components:", "# missing:", 1)} {
		if _, err := compare(a, "example", "example", exampleSystem, bad, systemBinary); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	a.Target = "macos"
	if _, err := compare(a, "example", "example", exampleSystem, good, systemBinary); err == nil {
		t.Fatal("accepted wrong target")
	}
}

func TestProbeActiveSystem(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "sw", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(bin, "zeditor"), "")
	if systemBinary(root, "zed") {
		t.Fatal("accepted non-executable")
	}
	if err := os.Chmod(filepath.Join(bin, "zeditor"), 0700); err != nil {
		t.Fatal(err)
	}
	if !systemBinary(root, "zed") || systemBinary(root, "gh") {
		t.Fatal("wrong probe")
	}
}

func TestManagedProgress(t *testing.T) {
	origin, _, catalog := approvedFixture(t)
	a, err := LoadApproved(t.Context(), catalog, "example")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "state", "managed-update.json")
	inspect := func(receipt string) *Update {
		u, err := compare(a, "example", "example", exampleSystem, receipt, func(string, string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		u.catalog, u.record = catalog, file
		if u.previous, err = readDecision(file); err != nil {
			t.Fatal(err)
		}
		return u
	}
	expect := func(status string) {
		d, err := readDecision(file)
		if err != nil || d.Status != status || d.Revision != a.Revision || d.Machine != "example" {
			t.Fatalf("%s: %#v %v", status, d, err)
		}
		fi, err := os.Stat(file)
		if err != nil || fi.Mode().Perm() != 0600 {
			t.Fatalf("progress mode: %v %v", fi, err)
		}
	}
	none := func() (string, string, error) { return exampleSystem, "", nil }
	first := inspect("")
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview wrote state")
	}
	if err := first.Defer(); err != nil {
		t.Fatal(err)
	}
	expect("deferred")
	if err := first.request(t.Context(), none); err == nil {
		t.Fatal("stale local selection accepted")
	}
	pending := inspect("")
	if !strings.Contains(pending.Instructions(), "deferred") {
		t.Fatal(pending.Instructions())
	}
	if err := pending.request(t.Context(), none); err != nil {
		t.Fatal(err)
	}
	expect("pending")
	// Retry gets the same pending result. A decision is never a host receipt.
	if err := pending.request(t.Context(), none); err != nil {
		t.Fatal(err)
	}
	if len(inspect("").Changes) == 0 {
		t.Fatal("pending mistaken for verified")
	}
	ok := exampleReceipt(t, a)
	active := func() (string, string, error) { return exampleSystem, ok, nil }
	if err := inspect("").request(t.Context(), active); err == nil {
		t.Fatal("accepted generation race")
	}
	expect("failed")
	if err := inspect(ok).request(t.Context(), active); err != nil {
		t.Fatal(err)
	}
	expect("verified")
	stale := inspect(ok)
	runGit(t, origin, "commit", "--allow-empty", "-qm", "main advanced")
	if err := stale.request(t.Context(), active); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	expect("failed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := stale.request(ctx, active); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
