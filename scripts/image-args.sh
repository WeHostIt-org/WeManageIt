#!/bin/sh
# Prints the docker build arguments of one of WeManageIt's images, for CI's
# image and release jobs:
#   docker build $(sh scripts/image-args.sh IMAGE) ...
#
# server, agent and runner are WeManageIt's own images. Each standalone app
# (docs/EDITIONS.md) is the server's Dockerfile built to its `edition` target
# (or `edition-scanner`, below) with the app's edition baked in as the
# default (internal/edition.Default), so adding an app means one line here,
# its name in EDITION_IMAGES in .gitlab-ci.yml and its Compose file
# (compose.<edition>.yaml).
# internal/edition's tests check this list against the editions' image keys.
#
#   sh scripts/image-args.sh --edition IMAGE   the app's edition ID (empty
#                                              for server, agent and runner)
#   sh scripts/image-args.sh --kind IMAGE      server, agent or runner: how
#                                              scripts/smoke-image.sh tests it
set -eu

mode=args
case ${1:-} in
--edition | --kind) mode=${1#--}; shift ;;
esac
image=${1:?usage: $0 [--edition|--kind] IMAGE}

edition= title=
case $image in
server | agent | runner) ;;
# Standalone apps: image) edition and product name.
wemonitorit) edition=status title=WeMonitorIt ;;
weobserveit) edition=observe title=WeObserveIt ;;
werecoverit) edition=backup title=WeRecoverIt ;;
wesecureit) edition=vulnerabilities title=WeSecureIt ;;
*) echo "unknown image $image" >&2; exit 2 ;;
esac

# The Dockerfile target of an app: edition, without the full image's tools,
# or edition-scanner, which adds Trivy back, for an app whose part scans for
# vulnerabilities. scripts/smoke-image.sh checks each app's tools.
target=edition
case $image in
wesecureit) target=edition-scanner ;;
esac

case $mode in
edition) echo "$edition" ;;
kind)
	case $image in agent | runner) echo "$image" ;; *) echo server ;; esac
	;;
*)
	case $image in
	server) echo "--file Dockerfile" ;;
	agent | runner) echo "--file Dockerfile.$image" ;;
	*) echo "--file Dockerfile --target $target --build-arg EDITION=$edition --build-arg IMAGE_TITLE=$title" ;;
	esac
	;;
esac
