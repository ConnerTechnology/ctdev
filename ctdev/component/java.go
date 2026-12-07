package component

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"

	"github.com/ConnerTechnology/ctdev/ctdev/platform"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// javaMinMajor is the oldest Java that counts as installed: the newest minimum
// of the components that depend on java. The TLA+ tools need Java 11 ("The
// TLA⁺ tools require Java 11+ to run", tlaplus/tlaplus README). Raise it when a
// dependent needs more; Detect then reports an older Java as missing, so
// installing the dependent puts a newer one in place.
const javaMinMajor = 11

// javaVersionRE takes the version string from `java -version`, which prints
// `openjdk version "21.0.13.1" 2026-11-17` or `java version "1.8.0_392"`.
var javaVersionRE = regexp.MustCompile(`version "([0-9][^"]*)"`)

var javaNumberRE = regexp.MustCompile(`[0-9]+`)

// javaMajor returns the feature release in `java -version` output: 8 for the
// old 1.8.0_x scheme, 21 for 21.0.1, 25 for 25-ea. 0 means no version, as when
// macOS's /usr/bin/java stub finds no JDK.
func javaMajor(versionOutput string) int {
	m := javaVersionRE.FindStringSubmatch(versionOutput)
	if m == nil {
		return 0
	}
	parts := javaNumberRE.FindAllString(m[1], 2)
	if len(parts) == 0 {
		return 0
	}
	major, _ := strconv.Atoi(parts[0])
	if major == 1 && len(parts) == 2 {
		major, _ = strconv.Atoi(parts[1])
	}
	return major
}

// javaOnPath returns the major version of the java on PATH, or 0 if there is
// none or it won't say. `java -version` writes to stderr.
func javaOnPath() int {
	if _, err := exec.LookPath("java"); err != nil {
		return 0
	}
	out, err := exec.Command("java", "-version").CombinedOutput()
	if err != nil {
		return 0
	}
	return javaMajor(string(out))
}

// javaInstalled is the Detect hook: only a Java new enough for every dependent
// counts, so a machine with Java 8 installs a newer one rather than skipping.
func javaInstalled() bool {
	return javaOnPath() >= javaMinMajor
}

// javaPackages is what each package manager installs: the distro's default
// headless runtime on apt (Java 21 on Ubuntu 24.04, 17 on Debian 12, never
// below 11 on a supported release), and the Eclipse Temurin JDK cask on macOS,
// whose pkg puts java where /usr/bin/java finds it. Homebrew's openjdk formula
// is keg-only, so /usr/bin/java would not find it without a sudo symlink.
func javaPackages(pm string) ([]string, error) {
	switch pm {
	case "apt":
		return []string{"default-jre-headless"}, nil
	case "brew":
		return []string{"--cask", "temurin"}, nil
	}
	return nil, unsupportedPMError("java", pm)
}

func javaInstall(ctx context.Context, opts ExecOpts) error {
	o := execOpts(opts)
	if !opts.Force && javaInstalled() {
		fmt.Fprintf(opts.Stdout, "Java %d already installed\n", javaOnPath())
		return nil
	}
	if found := javaOnPath(); found > 0 {
		fmt.Fprintf(opts.Stdout, "Java %d is older than the %d that ctdev's components need\n", found, javaMinMajor)
	}
	pm := platform.Detect().PackageManager
	pkgs, err := javaPackages(pm)
	if err != nil {
		return err
	}
	fmt.Fprintln(opts.Stdout, "Installing Java...")
	if pm == "brew" {
		if err := sysutil.Run(ctx, o, "brew", append([]string{"install"}, pkgs...)...); err != nil {
			return err
		}
	} else if err := sysutil.InstallPackage(ctx, o, pkgs...); err != nil {
		return err
	}
	if o.DryRun {
		return nil
	}
	// The package can install fine while PATH still finds an older java, as
	// when update-alternatives was pinned by hand. Say so instead of reporting
	// a Java that the dependents won't get.
	if got := javaOnPath(); got < javaMinMajor {
		return fmt.Errorf("java on PATH is still version %d after installing %v; ctdev needs %d or newer (on Linux, pick it with `sudo update-alternatives --config java`)", got, pkgs, javaMinMajor)
	}
	fmt.Fprintf(opts.Stdout, "Java %d installed\n", javaOnPath())
	return nil
}

// javaUninstall removes what javaInstall added. On apt it also removes the
// versioned runtime that default-jre-headless pulled in, unless another package
// still needs it.
func javaUninstall(ctx context.Context, opts ExecOpts) error {
	o := execOpts(opts)
	pm := platform.Detect().PackageManager
	fmt.Fprintln(opts.Stdout, "Removing Java...")
	var err error
	switch pm {
	case "apt":
		err = sysutil.APTGet(ctx, o, "remove", "-y", "--autoremove", "default-jre-headless")
	case "brew":
		err = sysutil.Run(ctx, o, "brew", "uninstall", "--cask", "temurin")
	default:
		return unsupportedPMError("java", pm)
	}
	if err != nil {
		return err
	}
	if !o.DryRun && javaOnPath() > 0 {
		fmt.Fprintln(opts.Stdout, "note: another java is still on PATH (not installed by ctdev); remove it with your package manager")
	}
	return nil
}
