package component

import (
	"archive/zip"
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// tlaplus installs the TLA+ tools (the TLC model checker, the SANY parser and
// PlusCal) as one pinned tla2tools.jar in the user's home, plus a `tlc` command
// that runs it on the java that the java component provides.
//
// The version is pinned, as kopia's is: the release publishes no checksum, so
// the hash below is the only thing that tells a good jar from a swapped one. It
// is the latest stable release; v1.8.0 is still a pre-release. A new version
// reaches a machine through a ctdev release, and `ctdev update` offers it (see
// TLAPlusInstalledVersion).
const TLAPlusVersion = "1.7.4"

// tlaplusJarSHA256 is the SHA-256 of tla2tools.jar from the v1.7.4 release
// (checked 2026-12-07; its manifest says X-Git-Tag v1.7.4, revision 5a47802).
// Update it with TLAPlusVersion.
const tlaplusJarSHA256 = "936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"

var tlaplusJarURL = "https://github.com/tlaplus/tlaplus/releases/download/v" + TLAPlusVersion + "/tla2tools.jar"

// tlcWrapper runs TLC from the installed jar. TLC recommends the parallel
// garbage collector and warns without it. Other tools in the jar run with
// `java -cp ~/.local/share/tlaplus/tla2tools.jar <class>`, such as tla2sany.SANY
// or pcal.trans.
const tlcWrapper = `#!/bin/sh
# Installed by ctdev (tlaplus): the TLC model checker from the pinned tla2tools.jar.
exec java -XX:+UseParallelGC -cp "$HOME/.local/share/tlaplus/tla2tools.jar" tlc2.TLC "$@"
`

// TLAPlusJar is where the jar goes. Scripts that run TLA+ tools directly
// can point at it.
func TLAPlusJar(home string) string {
	return filepath.Join(home, ".local", "share", "tlaplus", "tla2tools.jar")
}

func tlcPath(home string) string {
	return filepath.Join(home, ".local", "bin", "tlc")
}

// tlaplusInstalled is the Detect hook. Only the pinned jar counts, checked by
// its hash, so a re-run after a ctdev release replaces an older one.
func tlaplusInstalled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if _, err := os.Stat(tlcPath(home)); err != nil {
		return false
	}
	return sysutil.VerifyChecksum(TLAPlusJar(home), tlaplusJarSHA256) == nil
}

func tlaplusInstall(ctx context.Context, opts ExecOpts) error {
	if !opts.Force && tlaplusInstalled() {
		fmt.Fprintf(opts.Stdout, "TLA+ tools %s already installed\n", TLAPlusVersion)
		return nil
	}
	return TLAPlusUpdate(ctx, execOpts(opts))
}

// TLAPlusUpdate downloads the pinned jar, checks its hash and puts it and the
// tlc command in place. Everything stays in $HOME, so it never needs root.
func TLAPlusUpdate(ctx context.Context, o sysutil.Opts) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	jar, tlc := TLAPlusJar(home), tlcPath(home)
	fmt.Fprintf(o.Stdout, "Installing TLA+ tools %s...\n", TLAPlusVersion)
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] download %s, verify sha256 %s, install to %s\n", tlaplusJarURL, tlaplusJarSHA256, jar)
		fmt.Fprintf(o.Stdout, "[dry-run] write %s\n", tlc)
		return nil
	}
	for _, dir := range []string{filepath.Dir(jar), filepath.Dir(tlc)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// Download beside the destination, so the rename that replaces a working
	// jar happens only after the new one checks out.
	tmp, err := os.CreateTemp(filepath.Dir(jar), ".tla2tools-*.jar")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := sysutil.DownloadFile(ctx, tlaplusJarURL, tmp.Name()); err != nil {
		return err
	}
	if err := sysutil.VerifyChecksum(tmp.Name(), tlaplusJarSHA256); err != nil {
		return fmt.Errorf("tla2tools.jar %s: %w", TLAPlusVersion, err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), jar); err != nil {
		return err
	}
	if err := os.WriteFile(tlc, []byte(tlcWrapper), 0o755); err != nil {
		return err
	}
	// WriteFile keeps an existing file's mode.
	if err := os.Chmod(tlc, 0o755); err != nil {
		return err
	}
	fmt.Fprintf(o.Stdout, "TLA+ tools %s installed: run `tlc`, jar at %s\n", TLAPlusVersion, jar)
	return nil
}

// TLAPlusInstalledVersion returns the release of the installed jar, read from
// the X-Git-Tag line its manifest carries ("v1.7.4" gives "1.7.4"), or "" when
// no jar is installed. It reads the jar without running it.
func TLAPlusInstalledVersion() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return jarGitTag(TLAPlusJar(home))
}

func jarGitTag(path string) string {
	z, err := zip.OpenReader(path)
	if err != nil {
		return ""
	}
	defer z.Close()
	f, err := z.Open("META-INF/MANIFEST.MF")
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if tag, ok := strings.CutPrefix(strings.TrimSpace(s.Text()), "X-Git-Tag:"); ok {
			return strings.TrimPrefix(strings.TrimSpace(tag), "v")
		}
	}
	return ""
}

// tlaplusUninstall removes the jar's folder and the tlc command. The specs and
// TLC's state folders belong to whatever project ran it.
func tlaplusUninstall(ctx context.Context, opts ExecOpts) error {
	o := execOpts(opts)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, tlc := filepath.Dir(TLAPlusJar(home)), tlcPath(home)
	fmt.Fprintln(opts.Stdout, "Removing TLA+ tools...")
	if o.DryRun {
		fmt.Fprintf(o.Stdout, "[dry-run] rm -rf %s %s\n", dir, tlc)
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Remove(tlc); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
