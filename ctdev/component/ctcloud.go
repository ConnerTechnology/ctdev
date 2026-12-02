package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// The host is explicit so a GH_HOST pointing at another GitHub can't redirect
// the download.
const ctcloudRepo = "github.com/ConnerTechnology/cloud"

var ctcloudTagPattern = regexp.MustCompile(`^ctcloud/v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type ctcloudRelease struct {
	TagName      string `json:"tagName"`
	IsDraft      bool   `json:"isDraft"`
	IsPrerelease bool   `json:"isPrerelease"`
}

// ctcloudLatestTag ignores other tools' releases in the shared private repo.
// Compare numeric components rather than publication order or lexical tags.
func ctcloudLatestTag(releases []ctcloudRelease) (string, error) {
	latest := ""
	var best []string
	for _, r := range releases {
		parts := ctcloudTagPattern.FindStringSubmatch(r.TagName)
		if r.IsDraft || r.IsPrerelease || parts == nil {
			continue
		}
		newer := best == nil
		if best != nil {
			for i := 1; i <= 3; i++ {
				if parts[i] != best[i] {
					// No integer conversion: even an oversized tag cannot overflow.
					newer = len(parts[i]) > len(best[i]) || len(parts[i]) == len(best[i]) && parts[i] > best[i]
					break
				}
			}
		}
		if newer {
			latest, best = r.TagName, parts
		}
	}
	if latest == "" {
		return "", fmt.Errorf("no stable ctcloud/vMAJOR.MINOR.PATCH release found in %s", ctcloudRepo)
	}
	return latest, nil
}

func ctcloudAsset(goos, arch string) (string, error) {
	if (goos != "linux" && goos != "darwin") || (arch != "amd64" && arch != "arm64") {
		return "", fmt.Errorf("ctcloud has no %s/%s build: %w", goos, arch, ErrUnsupportedOS)
	}
	return "ctcloud-" + goos + "-" + arch, nil
}

func ctcloudVerifyChecksum(asset string, data, sums []byte) error {
	actual := sha256.Sum256(data)
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}
		if want != "" {
			return fmt.Errorf("duplicate checksum for %s in SHA256SUMS", asset)
		}
		decoded, err := hex.DecodeString(fields[0])
		if err != nil || len(decoded) != sha256.Size {
			return fmt.Errorf("invalid SHA256SUMS checksum for %s", asset)
		}
		want = strings.ToLower(fields[0])
	}
	if want == "" {
		return fmt.Errorf("no checksum for %s in SHA256SUMS", asset)
	}
	if got := hex.EncodeToString(actual[:]); got != want {
		return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", asset, want, got)
	}
	return nil
}

func ctcloudUserBin() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", "ctcloud"), nil
}

func ctcloudInstalled() bool {
	bin, err := ctcloudUserBin()
	if err != nil {
		return false
	}
	info, err := os.Stat(bin)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// ctcloudGH runs gh for output ctdev parses. stdout is kept apart from stderr,
// where gh writes warnings, and a failure carries gh's own explanation.
func ctcloudGH(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "gh", args...).Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
	}
	return out, err
}

// ctcloudAuth checks only the github.com account gh will use: a stale second
// account or another host must not block an install that would work.
func ctcloudAuth(ctx context.Context) error {
	if _, err := ctcloudGH(ctx, "auth", "status", "--hostname", "github.com", "--active"); err != nil {
		return fmt.Errorf("ctcloud releases are in the private %s repo; run gh auth login with access to that repo: %w", ctcloudRepo, err)
	}
	return nil
}

func ctcloudFetchTag(ctx context.Context) (string, error) {
	out, err := ctcloudGH(ctx, "release", "list", "--repo", ctcloudRepo, "--json", "tagName,isDraft,isPrerelease", "--limit", "100")
	if err != nil {
		return "", fmt.Errorf("list ctcloud releases in private %s repo (gh needs repo access): %w", ctcloudRepo, err)
	}
	var releases []ctcloudRelease
	if err := json.Unmarshal(out, &releases); err != nil {
		return "", fmt.Errorf("parse ctcloud releases: %w", err)
	}
	return ctcloudLatestTag(releases)
}

// CTCloudLatestVersion returns the newest stable ctcloud version for the update
// scan. gh supplies the credentials needed to read the private releases.
func CTCloudLatestVersion(ctx context.Context) (string, error) {
	if err := ctcloudAuth(ctx); err != nil {
		return "", err
	}
	tag, err := ctcloudFetchTag(ctx)
	return strings.TrimPrefix(tag, "ctcloud/v"), err
}

// CTCloudVersion reads the managed binary, like detection and uninstall, so a
// different ctcloud earlier on PATH cannot hide an update to this installation.
// It returns "" when the binary is missing or doesn't report a release version.
func CTCloudVersion(ctx context.Context) string {
	bin, err := ctcloudUserBin()
	if err != nil {
		return ""
	}
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	return parseCTCloudVersion(string(out))
}

func parseCTCloudVersion(out string) string {
	fields := strings.Fields(out)
	if len(fields) == 3 && fields[0] == "ctcloud" && fields[1] == "version" && ctcloudTagPattern.MatchString("ctcloud/v"+fields[2]) {
		return fields[2]
	}
	return ""
}

func ctcloudInstall(ctx context.Context, opts ExecOpts) error {
	if !opts.Force && alreadyInstalled("ctcloud") {
		fmt.Fprintln(opts.Stdout, "ctcloud already installed")
		return nil
	}
	return ctcloudInstallVersion(ctx, execOpts(opts), "")
}

// CTCloudUpdate reuses the verified installer, pinned to the version shown in
// the update checklist, even when a newer release appears during the scan.
func CTCloudUpdate(ctx context.Context, o sysutil.Opts, version string) error {
	return ctcloudInstallVersion(ctx, o, version)
}

func ctcloudInstallVersion(ctx context.Context, o sysutil.Opts, version string) error {
	asset, err := ctcloudAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	dest, err := ctcloudUserBin()
	if err != nil {
		return err
	}
	tag := "ctcloud/v" + version
	if version != "" && !ctcloudTagPattern.MatchString(tag) {
		return fmt.Errorf("invalid ctcloud version %q", version)
	}
	if o.DryRun {
		if version == "" {
			tag = "latest stable ctcloud/vMAJOR.MINOR.PATCH"
		}
		fmt.Fprintf(o.Stdout, "[dry-run] gh download %s from private %s (%s and SHA256SUMS), verify sha256, install to %s\n", tag, ctcloudRepo, asset, dest)
		return nil
	}
	if err := ctcloudAuth(ctx); err != nil {
		return err
	}
	if version == "" {
		tag, err = ctcloudFetchTag(ctx)
		if err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp("", "ctdev-ctcloud-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := sysutil.Run(ctx, o, "gh", "release", "download", tag, "--repo", ctcloudRepo, "--pattern", asset, "--pattern", "SHA256SUMS", "--dir", tmp); err != nil {
		return fmt.Errorf("download ctcloud %s: %w", tag, err)
	}
	src := filepath.Join(tmp, asset)
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ctcloud %s has no %s asset", tag, asset)
	}
	if err != nil {
		return err
	}
	sums, err := os.ReadFile(filepath.Join(tmp, "SHA256SUMS"))
	if err != nil {
		return err
	}
	if err := ctcloudVerifyChecksum(asset, data, sums); err != nil {
		return err
	}
	if err := sysutil.InstallUserBinary(ctx, o, src, dest); err != nil {
		return err
	}
	fmt.Fprintf(o.Stdout, "ctcloud %s installed\n", strings.TrimPrefix(tag, "ctcloud/v"))
	return nil
}

func ctcloudUninstall(ctx context.Context, opts ExecOpts) error {
	dest, err := ctcloudUserBin()
	if err != nil {
		return err
	}
	fmt.Fprintln(opts.Stdout, "Removing ctcloud...")
	return sysutil.Run(ctx, execOpts(opts), "rm", "-f", dest)
}
