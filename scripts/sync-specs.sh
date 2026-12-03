#!/bin/sh
# Refresh the vendored specs from a gpm-specs configs directory.
#
# usage: scripts/sync-specs.sh <gpm-specs-configs-dir>
#
# Replaces the *.yaml files under pkg/defaults/specs/{meta,formats,products,centers,cache} with the
# ones in the given directory (README.md, __init__.py and query/ are skipped),
# then records the source commit and remote in pkg/defaults/specs/SOURCE.
set -eu

if [ $# -ne 1 ] || [ ! -d "$1" ]; then
	echo "usage: $0 <gpm-specs-configs-dir>" >&2
	exit 2
fi
src=$(cd "$1" && pwd)
dst=$(cd "$(dirname "$0")/.." && pwd)/pkg/defaults/specs

for sub in meta products centers local; do
	if ! ls "$src/$sub"/*.yaml >/dev/null 2>&1; then
		echo "$0: no $sub/*.yaml under $src" >&2
		exit 1
	fi
done

# Files with "gipsyx" in their name are not from upstream and are kept.
clear() {
	for f in "$1"/*.yaml; do
		case "$(basename "$f")" in
		*gipsyx*) ;;
		*) rm -f "$f" ;;
		esac
	done
}

for sub in meta products centers; do
	mkdir -p "$dst/$sub"
	clear "$dst/$sub"
	cp "$src/$sub"/*.yaml "$dst/$sub/"
done

# Upstream keeps the format spec beside the product spec; here formats have a
# folder of their own, and every file in a folder is read as that folder's
# kind, so the format spec must not stay in products/.
mkdir -p "$dst/formats"
clear "$dst/formats"
mv "$dst/products/format_spec.yaml" "$dst/formats/format_spec.yaml"

# Upstream's local/ is cache/ here, and local_*.yaml is cache_*.yaml.
mkdir -p "$dst/cache"
clear "$dst/cache"
for f in "$src/local"/*.yaml; do
	name=$(basename "$f")
	cp "$f" "$dst/cache/cache_${name#local_}"
done

{
	echo "commit: $(git -C "$src" rev-parse HEAD)"
	echo "remote: $(git -C "$src" remote get-url origin)"
	echo "path:   ${src#$(git -C "$src" rev-parse --show-toplevel)/}"
} >"$dst/SOURCE"
