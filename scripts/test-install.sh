#!/usr/bin/env bash
# Exercise the standalone bootstrap on fixture release files, including on a
# PATH that only offers the native macOS SHA-256 verifier, and the PATH line it
# adds to a fixture HOME's shell startup file.
set -euo pipefail
installer=$(cd "$(dirname "$0")/.." && pwd)/install.sh
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
export FIXTURES="$scratch/release"
export INSTALL_DIR="$scratch/bin with spaces" CTDEV_VERSION=v1.2.3
export HOME="$scratch/home" SHELL=/bin/zsh
unset CTDEV_SKIP_VERIFY ZDOTDIR
mkdir -p "$FIXTURES" "$scratch/tools" "$HOME"

case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    amd64|x86_64) arch=amd64 ;;
    *) exit 1 ;;
esac
asset="ctdev-$(uname -s | tr '[:upper:]' '[:lower:]')-$arch"
cat > "$FIXTURES/$asset" <<'BINARY'
#!/bin/sh
printf '%s\n' "$0" "$@"
BINARY

# Isolate PATH so the downloader stays offline and each verifier runs alone.
for tool in awk bash chmod grep mkdir mktemp mv rm tail tr uname; do
    ln -s "$(command -v "$tool")" "$scratch/tools/$tool"
done
cat > "$scratch/tools/curl" <<'CURL'
#!/bin/sh
set -eu
[ "$1" = -fsSL ] && [ "$2" = -o ] || exit 1
file=${4##*/}
printf '%s\n' "$file" >> "$FIXTURES/downloads"
/bin/cat "$FIXTURES/$file" > "$3"
CURL
chmod +x "$scratch/tools/curl"

tested=0
for verifier in shasum sha256sum; do
    command -v "$verifier" >/dev/null || continue
    tested=1
    ln -s "$(command -v "$verifier")" "$scratch/tools/$verifier"
    hash=("$verifier")
    if [[ $verifier == shasum ]]; then hash+=(-a 256); fi
    digest=$("${hash[@]}" < "$FIXTURES/$asset")
    printf '%s  %s\n' "${digest%% *}" "$asset" > "$FIXTURES/SHA256SUMS"

    PATH="$scratch/tools" bash "$installer" >/dev/null
    cmp "$FIXTURES/$asset" "$INSTALL_DIR/ctdev"
    : > "$FIXTURES/downloads"
    PATH="$scratch/tools" bash "$installer" >/dev/null
    [[ $(cat "$FIXTURES/downloads") == SHA256SUMS ]]

    PATH="$scratch/tools" bash "$installer" --doctor --deep > "$scratch/report"
    ephemeral=$(head -n1 "$scratch/report")
    [[ $ephemeral != "$INSTALL_DIR/ctdev" && ! -e $ephemeral ]]
    [[ $(tail -n +2 "$scratch/report") == $'doctor\n--deep' ]]

    printf '%064d  %s\n' 0 "$asset" > "$FIXTURES/SHA256SUMS"
    if PATH="$scratch/tools" bash "$installer" > "$scratch/error" 2>&1; then
        echo "installer accepted a mismatched checksum" >&2
        exit 1
    fi
    grep -q 'Checksum mismatch' "$scratch/error"
    cmp "$FIXTURES/$asset" "$INSTALL_DIR/ctdev"
    rm "$INSTALL_DIR/ctdev" "$scratch/tools/$verifier"
done
[[ $tested == 1 ]]
# A custom INSTALL_DIR is the caller's to put on PATH.
[[ -z $(ls -A "$HOME") ]]

# The default INSTALL_DIR goes on PATH through one marked line, added once even
# when the binary is already installed, and on a line of its own.
export INSTALL_DIR="$HOME/.local/bin"
if command -v sha256sum >/dev/null; then hash=(sha256sum); else hash=(shasum -a 256); fi
ln -s "$(command -v "${hash[0]}")" "$scratch/tools/${hash[0]}"
digest=$("${hash[@]}" < "$FIXTURES/$asset")
printf '%s  %s\n' "${digest%% *}" "$asset" > "$FIXTURES/SHA256SUMS"
# shellcheck disable=SC2016 # the line install.sh writes, unexpanded
line='export PATH="$HOME/.local/bin:$PATH" # added by ctdev install.sh'
PATH="$scratch/tools" bash "$installer" >/dev/null
PATH="$scratch/tools" bash "$installer" >/dev/null
[[ $(cat "$HOME/.zshenv") == "$line" ]]
PATH="$scratch/tools:$INSTALL_DIR" bash "$installer" >/dev/null
[[ $(cat "$HOME/.zshenv") == "$line" ]]
printf 'export EXAMPLE=1' > "$HOME/.profile"
SHELL=/bin/bash PATH="$scratch/tools" bash "$installer" >/dev/null
[[ $(cat "$HOME/.profile") == "export EXAMPLE=1"$'\n'"$line" ]]
