package component

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// fakeJar returns a zip whose manifest names tag, like a tla2tools.jar.
func fakeJar(t *testing.T, tag string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("Manifest-Version: 1.0\r\nMain-class: tlc2.TLC\r\nX-Git-Tag: " + tag + "\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTLAFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func TestTLAPlusInstalledVersionReadsTheManifest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := TLAPlusInstalledVersion(); got != "" {
		t.Errorf("no jar: got %q, want empty", got)
	}
	writeTLAFile(t, TLAPlusJar(home), fakeJar(t, "v1.7.3"), 0o644)
	if got := TLAPlusInstalledVersion(); got != "1.7.3" {
		t.Errorf("got %q, want 1.7.3", got)
	}
}

// Detect hashes the jar, so a jar that only claims the pinned version in its
// manifest doesn't count.
func TestTLAPlusDetectHashesTheJar(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTLAFile(t, tlcPath(home), []byte(tlcWrapper), 0o755)
	writeTLAFile(t, TLAPlusJar(home), fakeJar(t, "v"+TLAPlusVersion), 0o644)
	if tlaplusInstalled() {
		t.Error("a jar that doesn't hash to the pin counted as installed")
	}
}

// A download that fails the hash leaves the installed jar and tlc alone.
func TestTLAPlusUpdateRejectsAJarThatFailsThePin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := fakeJar(t, "v1.7.3")
	writeTLAFile(t, TLAPlusJar(home), old, 0o644)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(fakeJar(t, "v"+TLAPlusVersion))
	}))
	defer srv.Close()
	orig := tlaplusJarURL
	tlaplusJarURL = srv.URL + "/tla2tools.jar"
	t.Cleanup(func() { tlaplusJarURL = orig })

	var out bytes.Buffer
	err := TLAPlusUpdate(context.Background(), sysutil.Opts{Stdout: &out})
	if err == nil || !strings.Contains(err.Error(), "tla2tools.jar") {
		t.Fatalf("want a checksum error naming the jar, got %v", err)
	}
	if got, _ := os.ReadFile(TLAPlusJar(home)); !bytes.Equal(got, old) {
		t.Error("the installed jar changed after a failed download")
	}
	if _, err := os.Stat(tlcPath(home)); !os.IsNotExist(err) {
		t.Errorf("tlc was written after a failed download: %v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(TLAPlusJar(home)), ".tla2tools-*"))
	if len(leftovers) != 0 {
		t.Errorf("temp downloads left behind: %v", leftovers)
	}
}

func TestTLCWrapperRunsTheInstalledJar(t *testing.T) {
	if !strings.Contains(tlcWrapper, `"$HOME/.local/share/tlaplus/tla2tools.jar"`) {
		t.Error("tlc doesn't point at the jar TLAPlusJar names")
	}
	if !strings.Contains(tlcWrapper, "tlc2.TLC \"$@\"") {
		t.Error("tlc doesn't pass its arguments to TLC")
	}
}

func TestTLAPlusUninstallRemovesOnlyItsFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTLAFile(t, TLAPlusJar(home), fakeJar(t, "v1.7.4"), 0o644)
	writeTLAFile(t, tlcPath(home), []byte(tlcWrapper), 0o755)
	other := filepath.Join(home, ".local", "bin", "other")
	writeTLAFile(t, other, []byte("#!/bin/sh\n"), 0o755)

	var out bytes.Buffer
	if err := tlaplusUninstall(context.Background(), ExecOpts{Stdout: &out, Stderr: &out}); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{filepath.Dir(TLAPlusJar(home)), tlcPath(home)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s still exists", gone)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("uninstall removed another command: %v", err)
	}
}
