#!/bin/sh
# Prints the section of CHANGELOG.md for a version such as 1.2.0. It is the text
# of the GitHub release, and the docs site shows the same file.
set -eu
notes=$(awk -v v="$1" '/^## /{on = ($2 == v)} on && !/^## /' "$(dirname "$0")/../CHANGELOG.md")
[ -n "$(printf %s "$notes" | tr -d '[:space:]')" ] || { echo "CHANGELOG.md has no section for $1" >&2; exit 1; }
printf '%s\n' "$notes"
