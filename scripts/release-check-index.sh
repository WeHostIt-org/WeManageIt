#!/bin/sh
# Checks a pushed multi-platform index against what the build produced and
# prints its digest, which scripts/release-sign.sh then signs:
#
#   sh scripts/release-check-index.sh REPOSITORY:TAG BUILT_DIGEST...
#
# BUILT_DIGEST is what each per-platform `docker buildx build --push
# --metadata-file` reported (containerimage.digest). With an attestation,
# that is a small index holding the platform's image manifest and its
# attestation manifest; without one, the image manifest itself. The index
# at REPOSITORY:TAG must hold exactly those manifests, no more and no fewer,
# or this fails and nothing is signed.
#
# Manifests are read by digest, which the registry client checks against
# the content, so the printed digest names the content that was checked
# even if the tag moves meanwhile. Needs docker buildx and jq. See
# docs/security/21-secrets-ssrf-deps.md (L-20).
set -eu

if [ $# -lt 2 ]; then
	echo "usage: $0 REPOSITORY:TAG BUILT_DIGEST..." >&2
	exit 2
fi
ref=$1
shift
repo=${ref%:*}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

is_digest() { echo "$1" | grep -qx 'sha256:[0-9a-f]\{64\}'; }

# The manifests each build produced.
: >"$tmp/want"
for d in "$@"; do
	if ! is_digest "$d"; then
		echo "$d is not a sha256 digest." >&2
		exit 1
	fi
	docker buildx imagetools inspect --raw "$repo@$d" >"$tmp/built"
	if jq -e '.manifests | type == "array"' "$tmp/built" >/dev/null; then
		jq -r '.manifests[].digest' "$tmp/built" >>"$tmp/want"
	else
		echo "$d" >>"$tmp/want"
	fi
done
sort "$tmp/want" >"$tmp/want.sorted"

# The index's digest: the hash of its raw manifest or, failing that, the
# digest buildx reports for the tag. Whichever is used, the index is read
# again by that digest and its entries compared.
docker buildx imagetools inspect --raw "$ref" >"$tmp/raw"
raw=sha256:$(sha256sum <"$tmp/raw" | cut -d' ' -f1)
reported=$(docker buildx imagetools inspect "$ref" --format '{{json .Manifest}}' | jq -r '.digest // empty')
for d in $raw $reported; do
	is_digest "$d" || continue
	docker buildx imagetools inspect --raw "$repo@$d" >"$tmp/index" 2>/dev/null || continue
	jq -e '.manifests | type == "array"' "$tmp/index" >/dev/null || continue
	jq -r '.manifests[].digest' "$tmp/index" | sort >"$tmp/got.sorted"
	if cmp -s "$tmp/want.sorted" "$tmp/got.sorted"; then
		echo "$ref is $d, holding exactly the built manifests:" >&2
		sed 's/^/  /' "$tmp/got.sorted" >&2
		echo "$d"
		exit 0
	fi
	echo "$ref ($d) does not hold exactly the built manifests." >&2
	echo "Built:" >&2
	sed 's/^/  /' "$tmp/want.sorted" >&2
	echo "In the index:" >&2
	sed 's/^/  /' "$tmp/got.sorted" >&2
	exit 1
done
echo "Cannot read the index digest of $ref." >&2
exit 1
