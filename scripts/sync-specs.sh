#!/bin/sh
# Refresh the vendored specs from a gpm-specs configs directory.
#
# usage: scripts/sync-specs.sh <gpm-specs-configs-dir>
#
# Replaces the *.yaml files under specs/{meta,products,centers,local} with the
# ones in the given directory (README.md, __init__.py and query/ are skipped),
# then records the source commit and remote in specs/SOURCE.
set -eu

if [ $# -ne 1 ] || [ ! -d "$1" ]; then
	echo "usage: $0 <gpm-specs-configs-dir>" >&2
	exit 2
fi
src=$(cd "$1" && pwd)
dst=$(cd "$(dirname "$0")/.." && pwd)/specs

for sub in meta products centers local; do
	if ! ls "$src/$sub"/*.yaml >/dev/null 2>&1; then
		echo "$0: no $sub/*.yaml under $src" >&2
		exit 1
	fi
done

for sub in meta products centers local; do
	mkdir -p "$dst/$sub"
	rm -f "$dst/$sub"/*.yaml
	cp "$src/$sub"/*.yaml "$dst/$sub/"
done

{
	echo "commit: $(git -C "$src" rev-parse HEAD)"
	echo "remote: $(git -C "$src" remote get-url origin)"
	echo "path:   ${src#$(git -C "$src" rev-parse --show-toplevel)/}"
} >"$dst/SOURCE"
