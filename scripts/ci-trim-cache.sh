#!/bin/sh
# Bounds a CI cache folder before the runner saves it, so caches stop
# growing with every pipeline and filling the runner's disk.
#
#   sh scripts/ci-trim-cache.sh start              at the start of a job
#   sh scripts/ci-trim-cache.sh DIR MAX_MB         before the cache is saved
#
# "start" leaves a marker in the project folder, dated one hour and a minute
# before the job started. Go's build cache moves an entry's time forward
# when a build uses it and the entry is over an hour old, so whatever is
# older than the marker afterwards was not used by this job: it is removed,
# which keeps what this run used. Then, if DIR is still over MAX_MB, all
# of it goes, and the next run starts from an empty cache rather than a
# full disk. Without a marker (or with TRIM_BY_USE=no, for caches whose
# tools do not mark what they use, such as cargo's target folder) only the
# size limit applies. Both steps print the size, so a job's log shows what
# its cache holds.
set -eu
marker=${CI_PROJECT_DIR:-.}/.ci-job-start
[ "${TRIM_BY_USE:-yes}" = yes ] || marker=/nonexistent
if [ "$1" = start ]; then
	touch -d "@$(($(date +%s) - 3660))" "$marker"
	exit 0
fi
dir=$1 max=$2
[ -d "$dir" ] || { echo "cache $dir: none"; exit 0; }
size() { du -sm "$dir" | cut -f1; }
echo "cache $dir: $(size) MB"
if [ -e "$marker" ]; then
	find "$dir" -type f ! -newer "$marker" -delete
	find "$dir" -mindepth 1 -type d -empty -delete
	echo "cache $dir: $(size) MB after removing what this job did not use"
fi
if [ "$(size)" -gt "$max" ]; then
	rm -rf "$dir"
	echo "cache $dir: over $max MB, removed; the next run starts empty"
fi
