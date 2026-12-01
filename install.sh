#!/usr/bin/env bash
set -euo pipefail

# Install ctdev - development environment manager
# Usage: curl -fsSL https://raw.githubusercontent.com/ConnerTechnology/ctdev/main/install.sh | bash
#
# Or, to check a machine without installing anything at all:
#   curl -fsSL .../install.sh | bash -s -- --doctor
#
# Or, to install one exact release system-wide (as root, e.g. a boot script):
#   CTDEV_VERSION=v1.2.3 INSTALL_DIR=/usr/local/bin bash install.sh
#
# `ctdev update` updates ctdev itself by running this script from the new release's
# tag (ctdev/cmd/update_apply.go), passing INSTALL_DIR (the running binary's
# directory) and CTDEV_VERSION. A release's install.sh must keep honoring both.

REPO="ConnerTechnology/ctdev"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

# EPHEMERAL runs ctdev from a temporary directory and deletes it afterwards,
# for machines you're only visiting. It touches no install directory, changes
# no PATH, and never calls sudo.
EPHEMERAL=0
DOCTOR_ARGS=()

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
BLUE='\033[0;34m'
NC='\033[0m'

# In ephemeral mode the diagnostic report owns stdout, so installer chatter
# goes to stderr — that way `| tee report.txt` captures the report alone.
log() {
    if [[ $EPHEMERAL -eq 1 ]]; then
        echo -e "$1" >&2
    else
        echo -e "$1"
    fi
}

info() { log "${BLUE}==>${NC} $1"; }
success() { log "${GREEN}[✓]${NC} $1"; }
warn() { log "${YELLOW}[!]${NC} $1"; }
error() { echo -e "${RED}[✗]${NC} $1" >&2; exit 1; }

usage() {
    cat <<'EOF'
Usage: install.sh [--doctor [doctor options]]

Installs the ctdev binary. With no arguments it installs the latest release
to ~/.local/bin, and if that is not on PATH, adds one line to your shell's
startup file that puts it there. If the binary already there matches that
release's checksum, it doesn't download it again.

Options:
  --doctor [args]    Don't install. Download ctdev to a temporary directory,
                     run 'ctdev doctor', then delete it. Nothing is left
                     behind and sudo is never used. Any following arguments
                     are passed to doctor (--deep, --report, --redact).
  -h, --help         Show this help.

Environment:
  INSTALL_DIR        Where to install (default: ~/.local/bin)
  CTDEV_VERSION      Release to install, e.g. v17.1.0 (default: latest)
  CTDEV_SKIP_VERIFY  Set to 1 to skip checksum verification
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --doctor)
            EPHEMERAL=1
            shift
            # Everything after --doctor belongs to doctor, including
            # anything that looks like an installer flag.
            DOCTOR_ARGS=("$@")
            break
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            error "Unknown option: $1\n  Run with --help for usage."
            ;;
    esac
done

# One cleanup path for every temporary thing, so the traps can't clobber each
# other as the script sets more of them up.
TMP=""
SUMS_TMP=""
RUN_DIR=""
cleanup() {
    if [[ -n "$TMP" ]]; then rm -f "$TMP"; fi
    if [[ -n "$SUMS_TMP" ]]; then rm -f "$SUMS_TMP"; fi
    if [[ -n "$RUN_DIR" ]]; then rm -rf "$RUN_DIR"; fi
    return 0
}
trap cleanup EXIT

if [[ $EPHEMERAL -eq 1 ]]; then
    RUN_DIR=$(mktemp -d)
    INSTALL_DIR="$RUN_DIR"
fi

detect_platform() {
    local os arch
    os=$(uname -s | tr '[:upper:]' '[:lower:]')
    arch=$(uname -m)

    case "$os" in
        linux)  os="linux" ;;
        darwin) os="darwin" ;;
        *)      error "Unsupported OS: $os" ;;
    esac

    case "$arch" in
        x86_64|amd64)  arch="amd64" ;;
        aarch64|arm64) arch="arm64" ;;
        *)             error "Unsupported architecture: $arch" ;;
    esac

    echo "${os}-${arch}"
}

get_latest_version() {
    local url="https://api.github.com/repos/${REPO}/releases/latest"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$url" | grep '"tag_name"' | head -1 | sed 's/.*"tag_name": *"//;s/".*//'
    elif command -v wget >/dev/null 2>&1; then
        wget -qO- "$url" | grep '"tag_name"' | head -1 | sed 's/.*"tag_name": *"//;s/".*//'
    else
        error "curl or wget is required"
    fi
}

download() {
    local url="$1" dest="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$dest" "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$dest" "$url"
    else
        error "curl or wget is required"
    fi
}

if [[ $EPHEMERAL -eq 0 ]]; then
    echo
    echo "  ┌─────────────────────────────────────┐"
    echo "  │  ctdev installer                    │"
    echo "  └─────────────────────────────────────┘"
    echo
fi

# Detect platform
PLATFORM=$(detect_platform)
info "Detected platform: $PLATFORM"

if [[ -n "${CTDEV_VERSION:-}" ]]; then
    # The value goes straight into download URLs, so accept a release tag
    # shape and nothing else.
    if [[ ! "$CTDEV_VERSION" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        error "CTDEV_VERSION must look like v1.2.3, got: $CTDEV_VERSION"
    fi
    VERSION="v${CTDEV_VERSION#v}"
    info "Requested version: $VERSION"
else
    info "Checking latest release..."
    VERSION=$(get_latest_version)
    if [[ -z "$VERSION" ]]; then
        error "Could not determine latest version. Check https://github.com/${REPO}/releases"
    fi
    info "Latest version: $VERSION"
fi

# Fetch the release's checksum first: it decides both whether the binary
# already installed can stay, and whether the download can be trusted. Fail
# closed: a missing SUMS file or SHA-256 verifier aborts the install — anyone
# who can tamper with the download path could otherwise just break the SUMS
# fetch to skip verification. CTDEV_SKIP_VERIFY=1 is the explicit escape hatch
# for old releases that predate checksum publishing.
SUMS_URL="https://github.com/${REPO}/releases/download/${VERSION}/SHA256SUMS"
expected=""
if [[ "${CTDEV_SKIP_VERIFY:-}" == "1" ]]; then
    warn "CTDEV_SKIP_VERIFY=1 — skipping checksum verification"
else
    if command -v sha256sum >/dev/null 2>&1; then
        hash_cmd=(sha256sum)
    elif command -v shasum >/dev/null 2>&1; then
        hash_cmd=(shasum -a 256)
    else
        error "sha256sum or shasum is required to verify the download"
    fi
    SUMS_TMP=$(mktemp)
    if ! download "$SUMS_URL" "$SUMS_TMP" 2>/dev/null; then
        error "Could not fetch SHA256SUMS for ${VERSION} — refusing to install an unverified binary.\n  Check that the release exists, retry, or set CTDEV_SKIP_VERIFY=1 if it predates checksums."
    fi
    expected=$(awk -v asset="ctdev-$PLATFORM" '$2 == asset || $2 == "*" asset { print $1 }' "$SUMS_TMP")
    if [[ -z "$expected" ]]; then
        error "No checksum entry for ctdev-${PLATFORM} in SHA256SUMS — refusing to install (or set CTDEV_SKIP_VERIFY=1)"
    fi
fi

# A new Mac's zsh has no startup file that puts ~/.local/bin on PATH, and
# Ubuntu's ~/.profile adds it only at the next login, so a fresh install left
# `ctdev` not found in a new terminal. This adds one line, marked so a re-run
# sees it and uninstall.sh removes it, to the startup file of the user's login
# shell: ~/.zshenv for zsh (every zsh reads it, and the zsh component replaces
# ~/.zshrc), the login profile for bash. Only for the default INSTALL_DIR: a
# custom one is the caller's to put on PATH. Runs on both exits, so re-running
# the installer fixes an install that predates it.
PATH_MARKER="# added by ctdev install.sh"
ensure_on_path() {
    if [[ ":$PATH:" == *":$INSTALL_DIR:"* ]]; then
        success "Ready! Run 'ctdev --help' to get started."
        echo
        return
    fi
    local profile="" f
    if [[ "$INSTALL_DIR" == "$HOME/.local/bin" ]]; then
        local shell="${SHELL:-}"
        case "${shell##*/}" in
            zsh) profile="${ZDOTDIR:-$HOME}/.zshenv" ;;
            bash)
                # bash reads the first of these that exists.
                profile="$HOME/.profile"
                for f in "$HOME/.bash_login" "$HOME/.bash_profile"; do
                    if [[ -f "$f" ]]; then profile="$f"; fi
                done
                ;;
        esac
    fi
    if [[ -z "$profile" ]]; then
        warn "$INSTALL_DIR is not in your PATH. Add it in your shell's startup file."
    elif grep -qF "$PATH_MARKER" "$profile" 2>/dev/null; then
        info "$profile already puts $INSTALL_DIR on PATH"
    else
        if [[ -s "$profile" && -n "$(tail -c1 "$profile")" ]]; then
            echo >> "$profile"
        fi
        echo "export PATH=\"\$HOME/.local/bin:\$PATH\" $PATH_MARKER" >> "$profile"
        success "Added $INSTALL_DIR to PATH in $profile"
    fi
    echo
    echo "  To use ctdev in this terminal now, run:"
    echo "    export PATH=\"$INSTALL_DIR:\$PATH\""
    echo
}

# Already there? A boot script runs this on every boot, and re-downloading a
# binary it already has is wasted time and one more way to fail. "There" means
# the file hashes to the release's checksum, not that it claims the version:
# this never runs the existing binary, which as root could be anything. With
# CTDEV_SKIP_VERIFY=1 there is nothing to compare against, so it reinstalls.
# Ephemeral runs start from an empty temp directory and never match.
if [[ $EPHEMERAL -eq 0 ]] && [[ -n "$expected" ]] && [[ -f "$INSTALL_DIR/ctdev" ]]; then
    current=$("${hash_cmd[@]}" < "$INSTALL_DIR/ctdev" | awk '{print $1}')
    if [[ "$current" == "$expected" ]]; then
        success "ctdev ${VERSION} is already installed at $INSTALL_DIR/ctdev"
        ensure_on_path
        exit 0
    fi
fi

# Create install directory
mkdir -p "$INSTALL_DIR"

# Download binary
BINARY_URL="https://github.com/${REPO}/releases/download/${VERSION}/ctdev-${PLATFORM}"
info "Downloading ctdev-${PLATFORM}..."

# Download into INSTALL_DIR so the final mv is a same-filesystem rename —
# atomic, so a crash mid-install can't leave a truncated binary in place.
TMP=$(mktemp "$INSTALL_DIR/.ctdev-download.XXXXXX")

if ! download "$BINARY_URL" "$TMP"; then
    error "Download failed. Check that a release exists for $PLATFORM at:\n  https://github.com/${REPO}/releases/tag/${VERSION}"
fi

if [[ -n "$expected" ]]; then
    actual=$("${hash_cmd[@]}" < "$TMP" | awk '{print $1}')
    if [[ "$expected" != "$actual" ]]; then
        error "Checksum mismatch for ctdev-${PLATFORM}.\n  expected: $expected\n  actual:   $actual"
    fi
    info "Checksum verified"
fi

# Install. mktemp creates the file 0600; a system-wide binary has to be
# readable by everyone, not just executable.
chmod 0755 "$TMP"
mv "$TMP" "$INSTALL_DIR/ctdev"
TMP=""
if [[ -n "$SUMS_TMP" ]]; then rm -f "$SUMS_TMP"; fi
SUMS_TMP=""

# Ephemeral: run from the temp directory and let the EXIT trap delete it.
# Nothing was installed, no PATH was touched, and the exit status is whatever
# doctor reported.
if [[ $EPHEMERAL -eq 1 ]]; then
    info "Running doctor (nothing is installed)..."
    log ""
    # The ${arr[@]+...} form keeps this working under `set -u` with an empty
    # array on bash 3.2, which is still what ships on macOS.
    "$INSTALL_DIR/ctdev" doctor ${DOCTOR_ARGS[@]+"${DOCTOR_ARGS[@]}"}
    exit $?
fi

trap - EXIT
RUN_DIR=""

success "ctdev ${VERSION} installed to $INSTALL_DIR/ctdev"
ensure_on_path
