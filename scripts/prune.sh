#!/usr/bin/env bash
# prune.sh - keep one build in the container registry: the one `latest` points at.
#
# A "version" in GHCR is not one image. A multi-arch build publishes the index
# (tagged latest and dated), one manifest per platform, a cosign bundle (tagged
# sha256-<subject>), that bundle's own manifests, and an attestation manifest. All
# of them are created within the same minute, which is the rule this script uses:
# keep everything created around `latest`, delete the rest, then prove the kept
# one still pulls, still carries two platforms, and still verifies.
#
#   scripts/prune.sh            list what would go, and stop
#   scripts/prune.sh --delete   delete it, then verify
set -euo pipefail

REPO=${REPO:-noelbennettz/amneziawg-controller}
PACKAGE=${PACKAGE:-amneziawg-controller}
WINDOW=${WINDOW:-300} # seconds either side of the newest version

api() { gh api -H 'Accept: application/vnd.github+json' "$@"; }

versions=$(api "/user/packages/container/${PACKAGE}/versions?per_page=100" \
	--jq '.[] | "\(.id)\t\(.created_at)\t\((.metadata.container.tags // []) | join(","))"')

latest=$(printf '%s\n' "$versions" | awk -F'\t' '$3 ~ /(^|,)latest(,|$)/ {print $2; exit}')
[ -n "$latest" ] || {
	echo "no version carries the latest tag" >&2
	exit 1
}
centre=$(date -u -d "$latest" +%s)

keep=""
drop=""
while IFS=$'\t' read -r id created tags; do
	[ -n "$id" ] || continue
	when=$(date -u -d "$created" +%s)
	if [ $((when - centre)) -le "$WINDOW" ] && [ $((centre - when)) -le "$WINDOW" ]; then
		keep+="$id"$'\t'"$created"$'\t'"${tags:-(manifest)}"$'\n'
	else
		drop+="$id"$'\t'"$created"$'\t'"${tags:-(manifest)}"$'\n'
	fi
done <<<"$versions"

printf 'keeping, around latest (%s):\n%s\n' "$latest" "$keep"
printf 'deleting:\n%s\n' "${drop:-  nothing}"

if [ "${1:-}" != "--delete" ]; then
	echo
	echo "dry run: pass --delete to remove the versions above"
	exit 0
fi

while IFS=$'\t' read -r id _; do
	[ -n "$id" ] || continue
	api -X DELETE "/user/packages/container/${PACKAGE}/versions/${id}" || echo "  ${id} could not be deleted (retry it by hand)"
done <<<"$drop"

echo
echo "== the kept build still works"
docker pull "ghcr.io/${REPO}:latest" >/dev/null
docker buildx imagetools inspect "ghcr.io/${REPO}:latest" | grep -E 'Platform:|Name:' | head -6
cosign verify "ghcr.io/${REPO}:latest" >/dev/null && echo "cosign verify: ok"
