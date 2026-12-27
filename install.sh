#!/bin/sh
# Installs or updates the DataDack CLI on Linux and macOS, for this user.
#
#   DATADACK_VERSION      version to install, such as 1.2.0 (default: the latest)
#   DATADACK_INSTALL_DIR  folder for the command (default: ~/.local/bin, or
#                         /usr/local/bin for root)
set -eu

RELEASES=https://github.com/DataDack/cli/releases
BIN=ddc
OLD=datadack # its name before 0.3.0

say() { printf '%s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

fetch() { curl -fsSL --retry 3 -o "$tmp/$2" "$RELEASES/$1/$2"; }

main() {
    have curl || die "curl is needed"
    have tar || die "tar is needed"

    os=$(uname -s)
    arch=$(uname -m)
    case $os in
    Linux) os=linux ;;
    Darwin)
        os=darwin
        # A shell under Rosetta calls an Apple chip x86_64.
        if [ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ]; then arch=arm64; fi
        ;;
    *) die "$os is not supported here; on Windows use install.ps1" ;;
    esac
    case $arch in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "there is no build for $arch" ;;
    esac

    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM

    version=${DATADACK_VERSION:-}
    version=${version#v}
    from=latest/download
    if [ -n "$version" ]; then from=download/v$version; fi
    fetch "$from" checksums.txt || die "release ${version:-latest} was not found at $RELEASES"
    # The list of files also says which version is the latest.
    for BIN in "$BIN" "$OLD"; do
        file=$(awk -v end="_${os}_$arch.tar.gz" -v start="${BIN}_" '
            index($2, start) == 1 && substr($2, length($2) - length(end) + 1) == end { print $2; exit }' "$tmp/checksums.txt")
        [ -z "$file" ] || break
    done
    [ -n "$file" ] || die "this release has no build for $os/$arch"
    version=${file#"${BIN}_"}
    version=${version%"_${os}_$arch.tar.gz"}

    say "Installing DataDack CLI $version ($os/$arch)"
    fetch "download/v$version" "$file" || die "could not download $file"
    want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
    if have sha256sum; then
        got=$(sha256sum <"$tmp/$file")
    else
        got=$(shasum -a 256 <"$tmp/$file")
    fi
    got=${got%% *}
    if [ -z "$want" ] || [ "$want" != "$got" ]; then
        die "$file does not match its checksum; nothing was installed"
    fi

    mkdir "$tmp/new"
    tar -xzf "$tmp/$file" -C "$tmp/new"
    chmod 755 "$tmp/new/$BIN"
    "$tmp/new/$BIN" version >/dev/null || die "the downloaded command does not run here"

    if [ "$(id -u)" = 0 ]; then
        dir=${DATADACK_INSTALL_DIR:-/usr/local/bin}
        share=/usr/local/share
    else
        dir=${DATADACK_INSTALL_DIR:-$HOME/.local/bin}
        share=${XDG_DATA_HOME:-$HOME/.local/share}
    fi
    mkdir -p "$dir" || die "$dir could not be made; choose another with DATADACK_INSTALL_DIR"
    # Copied beside the old one and then renamed, so a running command is not
    # disturbed and a full disk leaves the old one in place.
    { cp "$tmp/new/$BIN" "$dir/.$BIN.new" && mv -f "$dir/.$BIN.new" "$dir/$BIN"; } ||
        die "$dir is not writable; choose another with DATADACK_INSTALL_DIR"

    # The rest is a help, not a need.
    { mkdir -p "$share/man/man1" && cp "$tmp/new/man/"*.1 "$share/man/man1/"; } 2>/dev/null ||
        say "The manual pages were not installed."
    { mkdir -p "$share/bash-completion/completions" &&
        "$dir/$BIN" completion bash >"$share/bash-completion/completions/$BIN"; } 2>/dev/null ||
        say "The bash suggestions were not installed."

    # Someone who had the old name keeps it, as a link to the new one.
    if [ "$BIN" != "$OLD" ] && [ -f "$dir/$OLD" ] && [ ! -L "$dir/$OLD" ]; then
        { ln -s "$BIN" "$dir/.$OLD.new" && mv -f "$dir/.$OLD.new" "$dir/$OLD"; } || die "$dir/$OLD could not be replaced"
        rm -f "$share/man/man1/$OLD.1" "$share/man/man1/$OLD"-*.1
        cp "$share/bash-completion/completions/$BIN" "$share/bash-completion/completions/$OLD" 2>/dev/null || true
        say "The command is now called $BIN. The old name, $OLD, still works."
    fi

    say "Installed $dir/$BIN"
    # A chosen version stays. Versions before 0.2.0 do not know the command.
    if [ -n "${DATADACK_VERSION:-}" ]; then "$dir/$BIN" update --auto notify >/dev/null 2>&1 || true; fi
    say ""
    case ":$PATH:" in
    *":$dir:"*) ;;
    *)
        say "Add it to your PATH, in ~/.bashrc or ~/.zshrc:"
        say "  export PATH=\"$dir:\$PATH\""
        say ""
        ;;
    esac
    case ${SHELL:-} in
    */zsh)
        say "For Tab suggestions, add to ~/.zshrc after compinit:"
        say "  source <($BIN completion zsh)"
        say ""
        ;;
    esac
    say "To start, open a new terminal and run:"
    say "  $BIN login"
}

# Last, so that half a download does nothing.
main
