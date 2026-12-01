package sysutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPutOnPathAddsTheFirstDirHoldingTheCommand(t *testing.T) {
	empty, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "brew"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", empty)

	if !putOnPath("brew", []string{empty, bin}) {
		t.Fatal("putOnPath reported brew missing")
	}
	if !CommandExists("brew") {
		t.Fatalf("brew not found on PATH %q", os.Getenv("PATH"))
	}
}

func TestPutOnPathSkipsAFileThatIsNotExecutable(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "brew"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())

	if putOnPath("brew", []string{bin}) {
		t.Fatal("putOnPath accepted a brew that can't run")
	}
}
