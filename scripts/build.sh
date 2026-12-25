#!/bin/sh
# Builds the Mac programs into OUTDIR (default: build/ in the repository root).
set -eu

if [ "$#" -gt 1 ]; then
	echo "usage: scripts/build.sh [outdir]" >&2
	exit 64
fi
root=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-"$root/build"}
mkdir -p "$out"
out=$(cd "$out" && pwd)

cd "$root"
go build -trimpath -o "$out/" \
	./daemon/cmd/name14d \
	./daemon/cmd/name14 \
	./daemon/cmd/name14-devclient \
	./daemon/cmd/name14-fakepush \
	./adapters/dori-dock/cmd/name14-adapter-dori-dock
