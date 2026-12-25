#!/bin/sh
# Prints the licences of the Go modules built into the command. They ask to be
# passed on with it.
set -eu
for os in linux darwin windows; do
    GOOS=$os CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/cli
done | sort -u | while read -r path version dir; do
    found=
    for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
        [ -f "$f" ] || continue
        found=1
        printf '==== %s %s: %s\n\n' "$path" "$version" "${f##*/}"
        cat "$f"
        printf '\n'
    done
    [ -n "$found" ] || { echo "$path has no licence file" >&2; exit 1; }
done
printf '==== The Go standard library\n\n'
if [ -f "$(go env GOROOT)/LICENSE" ]; then
    cat "$(go env GOROOT)/LICENSE"
else # some Linux packages of Go leave it out
    echo "Copyright 2009 The Go Authors. The licence is that of golang.org/x/term above."
fi
