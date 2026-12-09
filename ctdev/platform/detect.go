package platform

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

type OS string

const (
	Linux   OS = "linux"
	MacOS   OS = "macos"
	Windows OS = "windows"
	Unknown OS = "unknown"
)

type Info struct {
	OS             OS
	Distro         string // "linuxmint", "ubuntu", etc.
	DistroVersion  string // "22.2", "24.04", etc. (VERSION_ID)
	Codename       string // "noble", "jammy", etc. (UBUNTU_CODENAME or VERSION_CODENAME)
	Arch           string // "amd64", "arm64"
	PackageManager string // "apt", "dnf", "pacman", "brew", "nix", "unknown", or "" on Windows
	IsContainer    bool
}

var (
	cachedInfo Info
	detectOnce sync.Once
)

func Detect() Info {
	detectOnce.Do(func() {
		cachedInfo = detect()
	})
	return cachedInfo
}

func detect() Info {
	info := Info{
		OS:   detectOS(),
		Arch: detectArch(),
	}
	info.Distro, info.DistroVersion, info.Codename = detectDistro()
	info.PackageManager = detectPackageManager(info.OS, info.Distro)
	info.IsContainer = detectContainer()
	return info
}

func detectOS() OS {
	switch runtime.GOOS {
	case "linux":
		return Linux
	case "darwin":
		return MacOS
	case "windows":
		return Windows
	default:
		return Unknown
	}
}

func detectArch() string {
	return runtime.GOARCH
}

func detectDistro() (id, version, codename string) {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "", "", ""
	}
	return parseOSRelease(string(data))
}

// parseOSRelease reads os-release's ID, VERSION_ID and codename. The codename
// is UBUNTU_CODENAME when set, so an Ubuntu derivative (Linux Mint 22 reports
// VERSION_CODENAME=zena) gets the Ubuntu release its packages are built for.
func parseOSRelease(data string) (id, version, codename string) {
	var versionCodename string
	for _, line := range strings.Split(data, "\n") {
		if strings.HasPrefix(line, "ID=") {
			id = strings.Trim(strings.TrimPrefix(line, "ID="), "\"")
		}
		if strings.HasPrefix(line, "VERSION_ID=") {
			version = strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), "\"")
		}
		if strings.HasPrefix(line, "UBUNTU_CODENAME=") {
			codename = strings.Trim(strings.TrimPrefix(line, "UBUNTU_CODENAME="), "\"")
		}
		if strings.HasPrefix(line, "VERSION_CODENAME=") {
			versionCodename = strings.Trim(strings.TrimPrefix(line, "VERSION_CODENAME="), "\"")
		}
	}
	if codename == "" {
		codename = versionCodename
	}
	return id, version, codename
}

func detectPackageManager(osType OS, distro string) string {
	// NixOS packages come from the system configuration, regardless of PATH.
	if osType == Linux && distro == "nixos" {
		return "nix"
	}
	if osType == MacOS {
		return "brew"
	}
	// ctdev installs nothing on Windows — it's a diagnostic tool there — so
	// report no package manager rather than "unknown", which would imply we
	// looked for one and failed.
	if osType == Windows {
		return ""
	}
	managers := []struct {
		cmd  string
		name string
	}{
		{"apt", "apt"},
		{"dnf", "dnf"},
		{"pacman", "pacman"},
	}
	for _, m := range managers {
		if _, err := exec.LookPath(m.cmd); err == nil {
			return m.name
		}
	}
	return "unknown"
}

func detectContainer() bool {
	if os.Getenv("REMOTE_CONTAINERS") != "" || os.Getenv("CODESPACES") != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}
