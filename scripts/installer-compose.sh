#!/bin/sh
# Prints a Compose file of this repository as the installer writes it
# (deploy/install/install.sh): the images and the port come from the .env
# file beside it, so an upgrade changes values and never edits the file.
#
#   sh scripts/installer-compose.sh compose.yaml
set -eu
[ $# = 1 ] && [ -f "$1" ] || { echo "usage: $0 <compose file>" >&2; exit 2; }
out=$(sed \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/\${WMI_IMAGE_PREFIX:-}server:.*$#\1${WMI_SERVER_IMAGE:?}#' \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/\${WMI_IMAGE_PREFIX:-}runner:.*$#\1${WMI_RUNNER_IMAGE:?}#' \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/\${WMI_IMAGE_PREFIX:-}agent:.*$#\1${WMI_AGENT_IMAGE:?}#' \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/\${WMI_IMAGE_PREFIX:-}\${WMI_IMAGE:.*$#\1${WMI_SERVER_IMAGE:?}#' "$1")
# Every image must be one the installer names, or pinned by digest.
loose=$(printf '%s\n' "$out" | grep -E '^ *image:' | grep -Ev 'image: (\$\{WMI_(SERVER|RUNNER|AGENT)_IMAGE:\?\}|[^ ]+@sha256:[0-9a-f]{64})$' || true)
[ -z "$loose" ] || { printf 'an image is neither pinned nor chosen by the installer:\n%s\n' "$loose" >&2; exit 1; }
printf '%s\n' "$out" | grep -q 'WMI_SERVER_IMAGE' || { echo "$1 has no Core image the installer knows" >&2; exit 1; }
printf '%s\n' "$out" | grep -q 'WMI_PORT' || { echo "$1 has no port the installer knows" >&2; exit 1; }
# Nothing is published on every address unless WMI_BIND says so.
open=$(printf '%s\n' "$out" | grep -E '^ *- "?[^ ]*[0-9}]:[0-9]+"?$' | grep -v '"${WMI_BIND:-127.0.0.1}:' || true)
[ -z "$open" ] || { printf 'a port is published without WMI_BIND:\n%s\n' "$open" >&2; exit 1; }
printf '%s\n' "$out"
