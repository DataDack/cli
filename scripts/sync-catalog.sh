#!/usr/bin/env bash
# Refresh the vendored tool catalogue from a cloud_platform checkout.
#
#   scripts/sync-catalog.sh [path-to-cloud_platform] [git-ref]
#
# Reads the files out of git (default origin/main), never the working tree, so
# a feature branch checked out there cannot leak in. Records the commit in
# internal/catalog/data/SOURCE.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
repo="${1:-$root/../cloud_platform}"
ref="${2:-origin/main}"
src="apps/mcpserver/tools/catalog"
dst="$root/internal/catalog/data"

commit="$(git -C "$repo" rev-parse --verify "$ref^{commit}")"
date="$(git -C "$repo" show -s --format=%cI "$commit")"
files="$(git -C "$repo" ls-tree --name-only "$commit" "$src/" | grep '\.json$')"
[ -n "$files" ] || { echo "no catalogue files at $commit" >&2; exit 1; }

# Only service.json is synced; the other files of a module are written here.
# A module removed upstream loses its service.json, and the tests then say so.
rm -f "${dst:?}"/*/service.json
while IFS= read -r f; do
  module="$(basename "$f" .json)"
  mkdir -p "$dst/$module"
  git -C "$repo" show "$commit:$f" > "$dst/$module/service.json"
done <<< "$files"
printf 'repo: cloud_platform\npath: %s\ncommit: %s\ndate: %s\n' "$src" "$commit" "$date" > "$dst/SOURCE"
echo "catalogue synced from $commit"
echo "now run: go test ./...   (names.lock lists the commands that must not disappear)"
