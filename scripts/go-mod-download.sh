#!/bin/sh
# Downloads the Go modules of each module directory given (default: the
# repository's own), trying again after a pause when the module proxy
# drops a download. CI runs it before building, so a passing network fault
# does not fail the job; with the module cache restored there is nothing
# to download and it returns at once.
#
#   sh scripts/go-mod-download.sh [DIR...]
set -eu
[ $# -gt 0 ] || set -- .
attempts=5
for dir in "$@"; do
	n=1
	until (cd "$dir" && go mod download); do
		if [ "$n" -ge "$attempts" ]; then
			echo "The Go modules of $dir could not be downloaded after $attempts attempts." >&2
			exit 1
		fi
		echo "Downloading the Go modules of $dir failed (attempt $n of $attempts); trying again in $((n * 15)) seconds." >&2
		sleep $((n * 15))
		n=$((n + 1))
	done
done
