#!/bin/sh
# Prints a Compose file of this repository as the installer writes it
# (deploy/install/install.sh): the images and the port come from the .env
# file beside it, so an upgrade changes values and never edits the file.
#
#   sh scripts/installer-compose.sh compose.yaml
set -eu
[ $# = 1 ] && [ -f "$1" ] || { echo "usage: $0 <compose file>" >&2; exit 2; }
out=$(sed \
	-e 's#^\( *image: \).*/server:latest$#\1${WMI_SERVER_IMAGE:?}#' \
	-e 's#^\( *image: \).*/runner:latest$#\1${WMI_RUNNER_IMAGE:?}#' \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/agent:.*$#\1${WMI_AGENT_IMAGE:?}#' \
	-e 's#^\( *image: \)\${WMI_REGISTRY.*}/\${WMI_IMAGE.*$#\1${WMI_SERVER_IMAGE:?}#' \
	-e 's#^\( *- \)"9387:8080"$#\1"${WMI_PORT:-9387}:8080"#' \
	-e 's#^\( *- \)"2222:2222"$#\1"${WMI_SFTP_PORT:-2222}:2222"#' "$1")
# Every image must be one the installer names, or pinned by digest.
loose=$(printf '%s\n' "$out" | grep -E '^ *image:' | grep -Ev 'image: (\$\{WMI_(SERVER|RUNNER|AGENT)_IMAGE:\?\}|[^ ]+@sha256:[0-9a-f]{64})$' || true)
[ -z "$loose" ] || { printf 'an image is neither pinned nor chosen by the installer:\n%s\n' "$loose" >&2; exit 1; }
printf '%s\n' "$out" | grep -q 'WMI_SERVER_IMAGE' || { echo "$1 has no Core image the installer knows" >&2; exit 1; }
printf '%s\n' "$out" | grep -q 'WMI_PORT' || { echo "$1 has no port the installer knows" >&2; exit 1; }
printf '%s\n' "$out"
