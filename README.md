# ctdev

[![Release](https://img.shields.io/github/v/release/ConnerTechnology/ctdev)](https://github.com/ConnerTechnology/ctdev/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Conner Technology's internal tool for managing and maintaining devices and the
networks they sit on.

It runs on our own devices today and on clients' devices later. The repository
is public so that a device can install from it, not as an invitation: there is
no support, and nothing here is a roadmap commitment to anyone outside Conner
Technology.

## Fresh Machine Setup

```bash
curl -fsSL https://raw.githubusercontent.com/ConnerTechnology/ctdev/main/install.sh | bash
export PATH="$HOME/.local/bin:$PATH"   # this terminal only: new ones already have it
ctdev install                    # pick the components this machine should have
ctdev configure                  # walk through the system settings
```

`ctdev --help` lists every command and flag.

## What ctdev does

**Components.** A component is one installable thing — a CLI tool, a desktop
app, a runtime, a container stack. `ctdev install` resolves its dependencies,
installs it and runs its configuration step, and is safe to re-run.

**Configure.** System settings, grouped into categories: the SSH server and its
hardening, suspend, automatic updates, the GPU driver, your git identity.
Interactive by default, or `--batch` for the recommended values.

**Update.** One scan across system packages, installed components, the runtimes
they manage and the container stacks ctdev brought up, then you pick what to
install.

**Backups.** `ctdev backup` shows whether the folder you're in is backed up,
sets it up with a destination, and backs it up whole with restic.

**Doctor.** A read-only health report for a machine and the network it sits
on — hardware, OS, DNS, routing, the path out — with a plain-English verdict for
each finding. It assumes nothing about the machine, so it works on one ctdev did
not set up, and it can run from a temporary directory without installing
anything.

ctdev's network job is two things. It **diagnoses any network**, including the
unmanaged devices it cannot be installed on, reading a UniFi, Synology or
Proxmox API when given a read-only key. And it **builds the machines that serve
a network** — a DNS node, a reverse proxy, a monitoring stack. It does not
configure an unmanaged device: it will not log into a router, a switch or an
access point to change a setting.

## Preview and render component profiles

These commands are available on `main`. From a source checkout, run
`go -C ctdev run . profile --help` at the repository root.

Use `ctdev profile resolve` to see which components a set of local TOML files
requests for a target. It reads the files and the component registry without
installing software, inspecting the target machine or changing your update
settings.

This example shares GitHub CLI across platforms and adds Zed on macOS.
Save it as `profiles/development.toml`.

```toml
components = ["gh"]

[macos]
components = ["zed"]
```

An assignment called `workstation.toml` can select that profile and add
Zsh for this machine.

```toml
profiles = ["development"]
components = ["zsh"]
```

```sh
ctdev profile resolve --target nixos --profiles-dir profiles workstation.toml
ctdev profile resolve --target macos --profiles-dir profiles --json workstation.toml
```

Pass multiple assignment files to combine their requirements. The result
lists each component once, with its direct sources and any components that
depend on it. Both file types support `[nixos]` and `[macos]` additions.
Only assignments can reference profiles. Resolution fails if a required
component or dependency lacks support for the selected target.

For NixOS, render the same assignments as a module for a specific login.

```sh
ctdev profile render --target nixos --user example --profiles-dir profiles workstation.toml
```

This prints a complete module to stdout with GitHub CLI and Zsh for the
example above. The login is always explicit, so you can render for another
machine. Edit the TOML and render again to make changes. Rendering leaves
files and the running system untouched. If validation fails, stdout stays empty.

## Propose a managed install or uninstall

Choose **This machine only** to change one machine, or choose a named
profile to share the change with its current and future users. Each machine
has one assignment file. It lists the profiles that machine uses and any
extra components for that machine alone.

In a trusted local checkout, save this as `catalog.toml` next to the
`profiles/` directory and `workstation.toml` from the example above.

```toml
profiles_dir = "profiles"

[machines.example]
target = "nixos"
assignment = "workstation.toml"
```

Paths are relative to the catalog directory. Register all machines that
share a profile so the preview can validate and report their changes.

```sh
ctdev install zed --managed catalog.toml --machine example --dry-run --scope machine
ctdev uninstall gh --managed catalog.toml --machine example --dry-run --scope profile:development
ctdev profile resolve --managed catalog.toml --machine example --target nixos
```

Use `--scope machine` or `--scope profile:NAME` to select a destination.
By default the edit changes the common list. Add `--platform-only` to edit the selected
machine's platform section. Removing a direct selection keeps any component
still required by another source or dependency. If a list contains comments
inside its brackets, edit that list manually to preserve the comments.

In a terminal, omit `--scope` to choose from the available scopes. Review
the diff and affected machines before confirming. Batch and noninteractive
runs require an explicit scope and write immediately unless you pass
`--dry-run`. The edit only changes TOML. Review and commit it through your
repository's normal process, including any regenerated NixOS modules.

On a build with `--managed` in `ctdev install --help`, you can set
`CTDEV_MANAGED` to the absolute catalog path for install and uninstall.
`CTDEV_MACHINE` defaults to the hostname. Explicit flags take precedence.
Older releases may ignore the environment variables and install locally.
Use explicit flags if you're unsure which binary is on PATH.

For an older catalog, combine each machine's `instance` and `deployment`
selections into its own assignment, preserving platform sections. Move
shared choices into named profiles. Replace both old keys with `assignment`
and check the resolved components before applying any changes.

## Review approved profile updates on NixOS

Run these on the managed machine as the user whose profile was rendered.
Use a trusted Git checkout with a configured `origin` and noninteractive read
access. The machine name must match the local hostname.

```sh
ctdev update --managed catalog.toml --machine example --profile-only --check
ctdev update --managed catalog.toml --machine example
```

The first command previews just the managed profile. The second includes
ordinary updates in the same checklist. The same `CTDEV_MANAGED` and
`CTDEV_MACHINE` defaults used for editing also work with `update` on a
build that supports `ctdev update --managed`. Without a binding, normal
standalone updates remain available.

Update reads the latest `origin/main` in temporary storage. Local edits,
staged files and unpublished commits stay out of the plan. An inaccessible
or invalid source stops the managed update. Check and dry-run modes skip
package index refreshes and use existing tracking refs for ordinary Git
tools. They still fetch the approved profile.

The profile is one optional checklist item. Selecting it records a request
locally. The VM does not contact an administrator, run an installer for that
profile, or switch its system. Unrelated software updates can still run.
Noninteractive managed updates only preview unless you specify `--yes`.
Use `--profile-only --yes` to record the request without ordinary updates.

The latest decision is in `$XDG_STATE_HOME/ctdev/managed-update.json`
(default `~/.local/state/ctdev/managed-update.json`). Pending, deferred
and failed decisions never count as proof of activation. Follow the host
operator's separate rollout procedure for the displayed revision.

The host writes `/var/lib/ctdev/managed-profile` after verification. Its first
three lines hold the full Git commit ID, machine name and active NixOS
store path. The remainder is the exact output of `ctdev profile render`.
The root-owned directory and file use modes 0755 and 0644. Without this
receipt the first check reports a missing baseline, even if the commands
are already present. Checks compare the module, system generation and
required executables. They do not test application health.

## Upgrading from older versions

On `main`, `ctdev update` preserves local profile files and the old applied
profile record. The retired `ctops` CLI is no longer installed or updated.
If your TOML files list `ctops`, remove that entry before resolving them.
To remove the old executable at `~/.local/bin/ctops`, run
`ctdev uninstall ctops` in standalone mode.

## What it does to a device

ctdev runs as you and escalates with `sudo` only for the steps that need it: a
package manager, a systemd unit, a file under `/etc` or `/usr/local`. Its own
files live in `~/.local/bin`, `~/.config/ctdev` and `~/.local/state/ctdev`, and
the uninstaller removes them, along with the scheduled-backup timer. It keeps
`~/.config/ctdev/backup`, this computer's backup keys, unless you pass `--purge`.

**No secret is ever stored in this repository.** Every secret is entered at its
`configure` step and written only to the device that needs it, owner-readable
only. Lose the device and you re-enter them from your password manager.

`ctdev doctor` changes nothing, sends no telemetry, and needs no root; a check
that would need it is skipped and says so.

**Releases ship a checksum file and are not signed.** `install.sh` verifies a
download against the release's `SHA256SUMS` and fails closed if it cannot, which
proves the file is the one the release page lists — not who built it.

## More

- [TROUBLESHOOTING.md](TROUBLESHOOTING.md) — symptoms and fixes on a live machine
- [Releases](https://github.com/ConnerTechnology/ctdev/releases) — what shipped in each version

## License

MIT — see [LICENSE](LICENSE).
