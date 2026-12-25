#!/bin/sh
# Installs or updates the DataDack CLI on Linux and macOS, for this user.
#
#   DATADACK_VERSION      version to install, such as 1.2.0 (default: the latest)
#   DATADACK_INSTALL_DIR  folder for the command (default: ~/.local/bin, or
#                         /usr/local/bin for root)
#
# While the repository is private it needs a GitHub login that can read it:
# GITHUB_TOKEN, GH_TOKEN, or the one of the gh command.
set -eu

REPO=DataDack/cli
API=https://api.github.com
WEB=https://github.com
BIN=datadack

say() { printf '%s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

# fetch URL FILE [ACCEPT]. The token goes through stdin, so it never shows in
# the list of processes.
fetch() {
    if [ -n "$token" ]; then
        printf 'header = "Authorization: Bearer %s"\n' "$token" |
            curl -fsSL --retry 3 -K - -H "Accept: ${3:-application/octet-stream}" -o "$2" "$1"
    else
        curl -fsSL --retry 3 -o "$2" "$1"
    fi
}

# lines puts each field of the release's JSON on a line of its own.
lines() { tr ',{}' '[\n*]' <"$tmp/release.json"; }

# asset NAME prints the API address of one of the release's files.
asset() {
    lines | awk -v want="$1" '
        /"url"[ ]*:[ ]*"[^"]*\/releases\/assets\/[0-9]+"/ { sub(/.*"url"[ ]*:[ ]*"/, ""); sub(/".*/, ""); url = $0 }
        /"name"[ ]*:/ { sub(/.*"name"[ ]*:[ ]*"/, ""); sub(/".*/, ""); if ($0 == want && url != "") { print url; exit } }'
}

download() {
    if [ -n "$token" ]; then
        url=$(asset "$1")
        [ -n "$url" ] || die "release $tag has no $1"
    else
        url=$WEB/$REPO/releases/download/$tag/$1
    fi
    fetch "$url" "$tmp/$1" || die "could not download $1"
}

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

    token=${GITHUB_TOKEN:-${GH_TOKEN:-}}
    if [ -z "$token" ] && have gh; then token=$(gh auth token 2>/dev/null || true); fi

    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM

    version=${DATADACK_VERSION:-}
    version=${version#v}
    private="no release was found. While $REPO is private, sign in first with: gh auth login"
    if [ -n "$token" ]; then
        which=latest
        if [ -n "$version" ]; then which=tags/v$version; fi
        fetch "$API/repos/$REPO/releases/$which" "$tmp/release.json" application/vnd.github+json ||
            die "no release was found, or your GitHub login may not read $REPO"
        tag=$(lines | sed -n 's/.*"tag_name"[ ]*:[ ]*"\([^"]*\)".*/\1/p' | head -n 1)
    elif [ -n "$version" ]; then
        tag=v$version
    else
        latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$WEB/$REPO/releases/latest" 2>/dev/null) || die "$private"
        tag=${latest##*/}
    fi
    case $tag in v[0-9]*) ;; *) die "$private" ;; esac
    version=${tag#v}

    say "Installing DataDack CLI $version ($os/$arch)"
    file=${BIN}_${version}_${os}_${arch}.tar.gz
    download checksums.txt
    download "$file"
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

    say "Installed $dir/$BIN"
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
