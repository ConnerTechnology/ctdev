package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCTCloudLatestTag(t *testing.T) {
	for _, tt := range []struct {
		name     string
		releases []ctcloudRelease
		want     string
	}{
		{"numeric minor", []ctcloudRelease{{TagName: "ctcloud/v0.9.0"}, {TagName: "ctcloud/v0.10.0"}}, "ctcloud/v0.10.0"},
		{"numeric major and patch", []ctcloudRelease{{TagName: "ctcloud/v2.99.99"}, {TagName: "ctcloud/v10.0.9"}, {TagName: "ctcloud/v10.0.10"}}, "ctcloud/v10.0.10"},
		{"unordered", []ctcloudRelease{{TagName: "ctcloud/v1.2.3"}, {TagName: "ctcloud/v1.2.3"}, {TagName: "ctcloud/v1.1.99"}}, "ctcloud/v1.2.3"},
		{"stable only", []ctcloudRelease{
			{TagName: "ctcloud/v9.0.0", IsDraft: true},
			{TagName: "ctcloud/v8.0.0", IsPrerelease: true},
			{TagName: "ctcloud/v7.0.0-rc.1"}, {TagName: "ctcloud/v7.0.0+build"},
			{TagName: "other/v99.0.0"}, {TagName: "v99.0.0"},
			{TagName: "ctcloud/v1.2.3"},
		}, "ctcloud/v1.2.3"},
		{"invalid", []ctcloudRelease{{TagName: "ctcloud/v1.2"}, {TagName: "ctcloud/v01.2.3"}, {TagName: "ctcloud/v1.2.3.4"}, {TagName: "ctcloud/v1.a.3"}}, ""},
		{"none", nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ctcloudLatestTag(tt.releases)
			if got != tt.want || (err != nil) != (tt.want == "") {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestCTCloudAsset(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		for _, arch := range []string{"amd64", "arm64"} {
			want := "ctcloud-" + goos + "-" + arch
			if got, err := ctcloudAsset(goos, arch); err != nil || got != want {
				t.Errorf("ctcloudAsset(%q, %q) = %q, %v; want %q", goos, arch, got, err, want)
			}
		}
	}
	for _, pair := range [][2]string{{"linux", "386"}, {"darwin", "arm"}, {"windows", "amd64"}} {
		if _, err := ctcloudAsset(pair[0], pair[1]); !errors.Is(err, ErrUnsupportedOS) {
			t.Errorf("%v: expected ErrUnsupportedOS, got %v", pair, err)
		}
	}
}

func TestCTCloudVerifyChecksum(t *testing.T) {
	data := []byte("synthetic ctcloud binary")
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	const asset = "ctcloud-linux-amd64"
	for _, tt := range []struct {
		name, sums string
		wantErr    bool
	}{
		{"match", sum + "  " + asset + "\n", false},
		{"multiple assets and uppercase", "\n" + sum + "  ctcloud-linux-arm64\n" + strings.ToUpper(sum) + "  " + asset + "\n", false},
		{"binary marker", sum + " *" + asset + "\n", false},
		{"missing", sum + "  ctcloud-linux-arm64\n", true},
		{"empty", "", true},
		{"mismatch", strings.Repeat("0", 64) + "  " + asset, true},
		{"bad hex", strings.Repeat("g", 64) + "  " + asset, true},
		{"short hash", "1234  " + asset, true},
		{"duplicate", sum + "  " + asset + "\n" + sum + "  " + asset, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ctcloudVerifyChecksum(asset, data, []byte(tt.sums)); (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestParseCTCloudVersion(t *testing.T) {
	for out, want := range map[string]string{
		"ctcloud version 0.10.0\n": "0.10.0",
		"ctcloud version 1.2.3":    "1.2.3",
		"":                         "",
		"other version 1.2.3":      "",
		"ctcloud version dev":      "",
		"ctcloud version 1.2":      "",
	} {
		if got := parseCTCloudVersion(out); got != want {
			t.Errorf("parseCTCloudVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

// All gh calls stay inside this shell stub, with no real gh on PATH.
func ctcloudTestEnv(t *testing.T) (dest, log string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	for _, name := range []string{"install", "rm"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	log = filepath.Join(t.TempDir(), "gh-calls")
	t.Setenv("CTCLOUD_TEST_LOG", log)
	t.Setenv("CTCLOUD_TEST_AUTH_FAIL", "")
	t.Setenv("CTCLOUD_TEST_LIST_FAIL", "")
	t.Setenv("CTCLOUD_TEST_NO_ASSET", "")
	t.Setenv("CTCLOUD_TEST_RELEASES", `[{"tagName":"ctcloud/v0.9.0"},{"tagName":"ctcloud/v0.10.0"}]`)
	data := "#!/bin/sh\nprintf 'ctcloud version 0.10.0\\n'\n"
	t.Setenv("CTCLOUD_TEST_BINARY", data)
	t.Setenv("CTCLOUD_TEST_SUM", fmt.Sprintf("%x", sha256.Sum256([]byte(data))))
	stub := `#!/bin/sh
printf '%s\n' "$*" >> "$CTCLOUD_TEST_LOG"
case "$1 $2" in
  'auth status')
    [ "$*" = 'auth status --hostname github.com --active' ] || exit 2
    [ -z "$CTCLOUD_TEST_AUTH_FAIL" ] ;;
  'release list')
    [ "$*" = 'release list --repo github.com/ConnerTechnology/cloud --json tagName,isDraft,isPrerelease --limit 100' ] || exit 2
    printf 'warning: synthetic gh notice\n' >&2
    if [ -n "$CTCLOUD_TEST_LIST_FAIL" ]; then
      printf 'HTTP 404: Not Found\n' >&2
      exit 1
    fi
    printf '%s' "$CTCLOUD_TEST_RELEASES" ;;
  'release download')
    shift 3
    [ "$1 $2" = '--repo github.com/ConnerTechnology/cloud' ] || exit 2
    shift 2
    [ "$1" = '--pattern' ] || exit 2
    asset=$2
    shift 2
    [ "$1 $2 $3" = '--pattern SHA256SUMS --dir' ] || exit 2
    dir=$4
    [ -n "$CTCLOUD_TEST_NO_ASSET" ] || printf '%s' "$CTCLOUD_TEST_BINARY" > "$dir/$asset"
    if [ "$CTCLOUD_TEST_SUM" = missing ]; then
      printf '' > "$dir/SHA256SUMS"
    else
      printf '%s  %s\n' "$CTCLOUD_TEST_SUM" "$asset" > "$dir/SHA256SUMS"
    fi ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	dest, err := ctcloudUserBin()
	if err != nil {
		t.Fatal(err)
	}
	return dest, log
}

func TestCTCloudInstallLifecycle(t *testing.T) {
	dest, log := ctcloudTestEnv(t)
	var out bytes.Buffer
	opts := ExecOpts{Stdout: &out}
	if err := ctcloudInstall(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	c := FindByName("ctcloud")
	if !c.IsInstalled() || CTCloudVersion(context.Background()) != "0.10.0" {
		t.Fatal("installed binary was not detected or did not report its version")
	}
	fi, err := os.Stat(dest)
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("installed mode: %v, %v", fi, err)
	}
	calls, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(calls), "release download ctcloud/v0.10.0 --repo ") {
		t.Fatalf("wrong release downloaded: %s, %v", calls, err)
	}
	t.Setenv("CTCLOUD_TEST_AUTH_FAIL", "1")
	if err := ctcloudInstall(context.Background(), opts); err != nil || !strings.Contains(out.String(), "ctcloud already installed") {
		t.Fatalf("installed check: %v, %s", err, out.String())
	}
	opts.Force = true
	if err := ctcloudInstall(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "gh auth login") || !strings.Contains(err.Error(), "private") {
		t.Fatalf("force must require private repo auth: %v", err)
	}
	if err := ctcloudUninstall(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if c.IsInstalled() || CTCloudVersion(context.Background()) != "" {
		t.Fatal("uninstalled binary still detected")
	}
}

func TestCTCloudInstallFailsClosed(t *testing.T) {
	for _, sum := range []string{"missing", strings.Repeat("0", 64), "bad"} {
		t.Run(sum, func(t *testing.T) {
			dest, _ := ctcloudTestEnv(t)
			t.Setenv("CTCLOUD_TEST_SUM", sum)
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				t.Fatal(err)
			}
			const old = "old synthetic binary"
			if err := os.WriteFile(dest, []byte(old), 0o755); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := ctcloudInstall(context.Background(), ExecOpts{Force: true, Stdout: &out}); err == nil {
				t.Fatal("installed an unchecked download")
			}
			if data, err := os.ReadFile(dest); err != nil || string(data) != old {
				t.Fatalf("old binary changed: %q, %v", data, err)
			}
		})
	}
}

func TestCTCloudLatestVersionErrors(t *testing.T) {
	for _, body := range []string{"not JSON", "[]", `[{"tagName":"other/v1.0.0"}]`} {
		t.Run(body, func(t *testing.T) {
			ctcloudTestEnv(t)
			t.Setenv("CTCLOUD_TEST_RELEASES", body)
			if _, err := CTCloudLatestVersion(context.Background()); err == nil {
				t.Fatal("expected release lookup error")
			}
		})
	}
}

func TestCTCloudDryRunAndCancellation(t *testing.T) {
	dest, log := ctcloudTestEnv(t)
	var out bytes.Buffer
	opts := ExecOpts{DryRun: true, Stdout: &out}
	if err := ctcloudInstall(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if err := ctcloudUninstall(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("dry-run executed gh: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatalf("dry-run created install directory: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ctcloudInstall(ctx, ExecOpts{Stdout: &out}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled install: %v", err)
	}
}

func TestCTCloudRegistry(t *testing.T) {
	c := FindByName("ctcloud")
	if c == nil {
		t.Fatal("ctcloud missing from registry")
	}
	if c.Category != CategoryInfra || c.Root != RootNever || c.Detect == nil || c.GoInstall == nil || c.GoUninstall == nil {
		t.Fatalf("wrong ctcloud registration: %+v", c)
	}
	if !reflect.DeepEqual(c.SupportedOS, []OS{OSLinux, OSMacOS}) || !reflect.DeepEqual(ResolveDependencies(Registry, []string{"ctcloud"}), []string{"gh", "ctcloud"}) {
		t.Fatalf("wrong platforms or dependencies: %+v", c)
	}
	if InstallNeedsRoot("apt", []string{"ctcloud"}, true) || UninstallNeedsRoot("apt", []string{"ctcloud"}) {
		t.Fatal("ctcloud asked for root")
	}
}

func TestCTCloudGHStderrNeverReachesParsedOutput(t *testing.T) {
	ctcloudTestEnv(t)
	if got, err := CTCloudLatestVersion(context.Background()); err != nil || got != "0.10.0" {
		t.Fatalf("a gh warning on stderr broke the release list: %q, %v", got, err)
	}
	t.Setenv("CTCLOUD_TEST_LIST_FAIL", "1")
	if _, err := CTCloudLatestVersion(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 404: Not Found") {
		t.Fatalf("gh's own error must reach the user, got %v", err)
	}
}

func TestCTCloudMissingAssetSaysSo(t *testing.T) {
	dest, _ := ctcloudTestEnv(t)
	t.Setenv("CTCLOUD_TEST_NO_ASSET", "1")
	var out strings.Builder
	err := ctcloudInstall(context.Background(), ExecOpts{Stdout: &out, Force: true})
	if err == nil || !strings.Contains(err.Error(), "has no ctcloud-") {
		t.Fatalf("want a missing-asset error, got %v", err)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Fatal("nothing may be installed without the asset")
	}
}
