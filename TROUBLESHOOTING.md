# Troubleshooting

## ctdev not found

ctdev installs to `~/.local/bin`, and `install.sh` puts that on `PATH` with one line, marked
`# added by ctdev install.sh`, in `~/.zshenv` for zsh or the login profile for bash. The terminal
that ran the installer doesn't have it yet: run `export PATH="$HOME/.local/bin:$PATH"` there, or
open a new one. Re-running the installer adds the line if it is missing:

```bash
curl -fsSL https://raw.githubusercontent.com/ConnerTechnology/ctdev/main/install.sh | bash
```

On Linux with bash, `~/.profile` is read at login, so log out and back in once.

**Not found over ssh, but found when logged in:** ctdev installs to `~/.local/bin`, which a
login shell puts on `PATH` and a one-off `ssh host command` does not. Run it through a login
shell, or by its full path:

```bash
ssh pi-01 'zsh -lc "ctdev doctor"'
ssh pi-01 '~/.local/bin/ctdev doctor'
```

## Permission denied

ctdev uses sudo automatically for operations that need root. If prompted for sudo fails, ensure your user is in the sudo group.

## Component shows as not installed

ctdev detects installed components via command existence and path checks. To force a re-deploy of configs:

```bash
ctdev install <component>         # Re-runs config deployment
ctdev install <component> --force # Full reinstall including package
```

## Upgrading from bash-based ctdev (pre-v9)

The v9.0 Go rewrite replaces symlinks with embedded config files. If you see dangling symlinks after upgrading:

```bash
ctdev install zsh tmux claude-code git   # Re-deploys all configs (claude-code shows a diff and asks first)
```

This replaces old symlinks (pointing to deleted `components/` directory) with regular files containing the embedded configs.

## Uninstalling

```bash
ctdev uninstall <component...>   # Remove specific components
curl -fsSL https://raw.githubusercontent.com/ConnerTechnology/ctdev/main/uninstall.sh | bash
```

Or manually: `rm ~/.local/bin/ctdev`

## macOS

**Homebrew and the Command Line Tools:** `ctdev install` puts both in place before it installs
anything, and finds `brew` in `/opt/homebrew/bin` or `/usr/local/bin` when it is not on `PATH`.
When Homebrew can't install the tools itself, ctdev opens Apple's dialog and waits: click Install
and it carries on. With `--batch` it stops instead; run `xcode-select --install`, then run it again.

**`brew` not found in your own shell:** `ctdev install zsh` adds Homebrew to `PATH`, or add to
`~/.zprofile`:
```bash
eval "$(/opt/homebrew/bin/brew shellenv)"  # Apple Silicon
eval "$(/usr/local/bin/brew shellenv)"     # Intel
```

**"Operation not permitted" for defaults:** Grant Terminal full disk access in System Preferences > Security & Privacy.

## Linux

**Expired APT GPG key (EXPKEYSIG):** Re-download signing keys:
```bash
ctdev update --refresh-keys
```

**Install pauses on a machine that just booted:** Another apt run (unattended-upgrades or apt-daily) holds an apt lock. ctdev waits up to 5 minutes for each lock it finds held, then fails with apt's "Could not get lock" error, which names the process holding it.

**A sudoers rule for apt-get stopped matching:** ctdev runs `sudo env DEBIAN_FRONTEND=noninteractive apt-get ...`, so a rule scoped to `/usr/bin/apt-get` no longer covers it. Allowing `/usr/bin/env` instead is the same as allowing everything.

**Fonts not showing:** Run `fc-cache -fv` and restart terminal.

**Package manager not detected:** Run `ctdev info` to see what was detected.

**Mosh to a Linux machine fails with "mosh-server needs a UTF-8 native locale":** `ctdev configure ssh` no longer offers Mosh support, and removed the `en_US.UTF-8` locale it had added (CTD-178). Plain SSH with tmux replaces it. To keep using Mosh, generate the locale yourself; ctdev won't remove it:
```bash
sudo locale-gen en_US.UTF-8
```

**The vscode.dev tunnel, lingering or the LAN-only firewall went away:** `ctdev configure ssh` no longer offers them and turned off, once, the ones ctdev had turned on (CTD-178). To get one back, set it up yourself and it stays: `code tunnel service install`, `sudo loginctl enable-linger $USER`, or your own `ufw` rules.

### Desktop Freezes (NVIDIA + Dual GPU)

Repeated system freezes on Linux Mint with Ryzen 7000 series (Raphael iGPU + discrete NVIDIA). The `amdgpu` driver loads for the unused iGPU and fails on suspend/resume cycles.

**1. Disable integrated GPU in BIOS** (recommended)

Disable the Ryzen iGPU in BIOS/UEFI. Verify with:
```bash
lsmod | grep amdgpu   # Should return nothing
```

If BIOS toggle is unavailable, blacklist the module:
```bash
echo "blacklist amdgpu" | sudo tee /etc/modprobe.d/blacklist-amdgpu.conf
sudo update-initramfs -u
sudo reboot
```

**2. NVIDIA suspend stability** (automated by `ctdev configure gpu` / `ctdev configure boot`)

`ctdev configure` handles these on NVIDIA systems:
- NVIDIA suspend/resume/hibernate systemd services (`ctdev configure gpu`)
- GRUB kernel parameters for video memory preservation (`ctdev configure boot`)

To check current status: `ctdev configure gpu --show`

To re-run GPU signing setup: `ctdev configure gpu`

**Monitoring:**
```bash
sudo journalctl -b -1 -p err                      # Errors from previous boot
sudo nvme smart-log /dev/nvme0n1 | grep unsafe     # Unsafe shutdown count
```

### Go is missing after an interrupted archive installation

On Linux, retry with `ctdev --force install go`. An official archive upgrade
keeps the previous installation in `/usr/local/go.ctdev-install/previous`
until the new tree is in place. The next archive installation recovers it if
the system stopped between the two renames.

## Zsh

**Oh My Zsh not loading:** Check `ls -la ~/.zshrc` — should be a regular file (not a symlink). Re-run `ctdev install zsh`.

**Pure prompt missing:** Delete `~/.zsh/pure` and reinstall: `ctdev install zsh --force`.

**Configs not updating:** `ctdev install zsh` always re-deploys .zshrc, aliases, exports, completions, and path configs even when oh-my-zsh is already installed.

**Garbled prompt over ssh from Ghostty:** backspace doesn't erase, or the prompt prints codes
such as `ESC[3242m`. The machine's ncurses has no entry for Ghostty's `TERM=xterm-ghostty`.
`ctdev install zsh` redeploys a `.zshrc` that falls back to `xterm-256color` there. To keep
Ghostty's own entry instead, copy it from the Mac once: `infocmp -x xterm-ghostty | ssh host -- tic -x -`.

**Many ssh-agent processes:** a `.zshrc` from before this fix started an agent in every shell
without `SSH_AUTH_SOCK`, and each one kept running. Re-run `ctdev install zsh`: shells now share
one agent on `$XDG_RUNTIME_DIR/ssh-agent.socket`. Then stop the old ones: `pkill -x -f 'ssh-agent -s'`.

**Cancel a hung install/update:** Ctrl-C terminates the currently running subprocess (apt-get, dkms, large downloads, etc.) thanks to ctx plumbing through the shell-out layer.

## Node/Ruby

**Version manager not found:** These are configured in `~/.zsh/path.zsh` (deployed by `ctdev install zsh`). Restart your shell after installing.

**`nodenv: version 'X' is not installed`:** a `.node-version` here, or the global version, names a Node that is gone. `ctdev configure node install X` puts it back, or `ctdev configure node install` picks another.

**A global npm command vanished after changing Node:** each Node version has its own global packages. `ctdev configure node install` and `update` offer to copy them; to do it by hand, `NODENV_VERSION=<old> nodenv exec npm ls -g --depth=0` lists them.

**Build failing:** Install dependencies first:
```bash
# macOS
brew install openssl readline libyaml

# Ubuntu/Debian
sudo apt install build-essential libssl-dev libyaml-dev zlib1g-dev libffi-dev
```

## Debugging

```bash
ctdev --dry-run install zsh      # Preview without changes
ctdev --verbose install zsh      # More output
ctdev info                       # System diagnostics
```

## Still stuck?

Open an issue with `ctdev info` output and the failing command.
