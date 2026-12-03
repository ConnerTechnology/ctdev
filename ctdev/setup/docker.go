package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// dockerDaemonConfigPath is Docker's daemon.json. ctdev's docker install
// writes it when there is none; the settings here change one key in it and
// keep every other key as they find it.
const dockerDaemonConfigPath = "/etc/docker/daemon.json"

// dockerNoForwardDropKey stops Docker setting the FORWARD policy to DROP. At
// boot Docker can start before anything else has turned IP forwarding on;
// it then turns forwarding on itself and sets DROP, which cuts off every
// other bridge that routes through the host, such as Incus's containers and
// VMs. The key also turns off that DROP's protection for Docker's own
// bridges, so --batch applies it only where Incus is installed.
const dockerNoForwardDropKey = "ip-forward-no-drop"

func gateDockerDaemon() bool {
	return gateLinux() && sysutil.CommandExists("dockerd")
}

func dockerForwardNotNeeded(ctx context.Context) string {
	if sysutil.DebInstalled(ctx, "incus") {
		return ""
	}
	return "Incus isn't installed"
}

func detectDockerKeepForwarding(_ context.Context) string {
	data, err := os.ReadFile(dockerDaemonConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "disabled"
	}
	if err != nil {
		return ValueUnknown
	}
	return keepForwardingValue(data)
}

// keepForwardingValue reads the setting's value from daemon.json's contents.
func keepForwardingValue(daemonJSON []byte) string {
	config, err := parseDaemonConfig(daemonJSON)
	if err != nil {
		return ValueUnknown
	}
	var on bool
	if json.Unmarshal(config[dockerNoForwardDropKey], &on) == nil && on {
		return "enabled"
	}
	return "disabled"
}

func applyDockerKeepForwarding(ctx context.Context, o sysutil.Opts, v string) error {
	data, err := os.ReadFile(dockerDaemonConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		return fmt.Errorf("read %s: %w", dockerDaemonConfigPath, err)
	}
	merged, err := withKeepForwarding(data, v == "enabled")
	if err != nil {
		return fmt.Errorf("%s: %w", dockerDaemonConfigPath, err)
	}
	return sysutil.SudoWriteFileMode(ctx, o, string(merged), dockerDaemonConfigPath, "0644")
}

// withKeepForwarding returns daemonJSON with ip-forward-no-drop set to true,
// or removed when on is false, and every other key unchanged. It refuses a
// file that isn't a JSON object rather than overwrite what it can't read.
func withKeepForwarding(daemonJSON []byte, on bool) ([]byte, error) {
	config, err := parseDaemonConfig(daemonJSON)
	if err != nil {
		return nil, fmt.Errorf("%w, not changing it", err)
	}
	if on {
		config[dockerNoForwardDropKey] = json.RawMessage("true")
	} else {
		delete(config, dockerNoForwardDropKey)
	}
	out, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// parseDaemonConfig reads daemon.json's top-level keys, each value kept as
// raw JSON so keys ctdev doesn't know survive a rewrite.
func parseDaemonConfig(daemonJSON []byte) (map[string]json.RawMessage, error) {
	var config map[string]json.RawMessage
	if err := json.Unmarshal(daemonJSON, &config); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if config == nil {
		return nil, errors.New("not a JSON object")
	}
	return config, nil
}
