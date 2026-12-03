#!/bin/sh
# Runs one shard of a Go package's tests, so parallel CI jobs can share a
# slow package. Tests are spread by their recorded durations
# (scripts/test-durations.txt: "<test> <seconds>"), longest first onto the
# least-loaded shard; tests without a duration count as the median. Stale
# durations only unbalance the shards, never skip a test.
#
#   sh scripts/test-shard.sh PACKAGE INDEX TOTAL [go test flags...]
#   sh scripts/test-shard.sh ./internal/server 2 6 -race -timeout 40m
#
# INDEX counts from 1, as GitLab's CI_NODE_INDEX does.
set -eu
pkg=$1 index=$2 total=$3
shift 3
durations=$(dirname "$0")/test-durations.txt

tests=$(go test "$@" -list '^Test' "$pkg" | grep '^Test' || true)
if [ -z "$tests" ]; then
	echo "no tests in $pkg" >&2
	exit 1
fi
mine=$(echo "$tests" | awk -v index_="$index" -v total="$total" -v durations="$durations" '
	BEGIN {
		while ((getline line < durations) > 0) {
			split(line, f, " ")
			if (f[1] != "" && f[1] !~ /^#/) known[f[1]] = f[2] + 0
		}
	}
	{ names[++n] = $1 }
	END {
		# The median recorded duration stands in for new tests.
		m = 0
		for (t in known) values[++m] = known[t]
		for (i = 2; i <= m; i++) for (j = i; j > 1 && values[j-1] > values[j]; j--) { v = values[j]; values[j] = values[j-1]; values[j-1] = v }
		median = m ? values[int((m + 1) / 2)] : 1
		for (i = 1; i <= n; i++) weight[i] = (names[i] in known) ? known[names[i]] : median
		# Longest first, by name on ties, so every shard computes the same split.
		for (i = 2; i <= n; i++) for (j = i; j > 1 && (weight[j-1] < weight[j] || (weight[j-1] == weight[j] && names[j-1] > names[j])); j--) {
			v = weight[j]; weight[j] = weight[j-1]; weight[j-1] = v
			v = names[j]; names[j] = names[j-1]; names[j-1] = v
		}
		for (s = 1; s <= total; s++) load[s] = 0
		for (i = 1; i <= n; i++) {
			best = 1
			for (s = 2; s <= total; s++) if (load[s] < load[best]) best = s
			load[best] += weight[i]
			if (best == index_) out = out (out == "" ? "" : "|") names[i]
		}
		print out
	}')
if [ -z "$mine" ]; then
	echo "shard $index of $total has no tests"
	exit 0
fi
echo "shard $index of $total: $(echo "$mine" | tr '|' ' ')"

# The failures are repeated after the run: Core's own log lines bury them,
# and the end of the job's log is what people read first.
log=$(mktemp)
result=$(mktemp)
echo 1 >"$result"
{
	status=0
	go test "$@" -run "^($mine)\$" "$pkg" 2>&1 || status=$?
	echo "$status" >"$result"
} | tee "$log"
status=$(cat "$result")
if [ "$status" != 0 ]; then
	echo
	echo "==== What failed in shard $index of $total (go test exit $status) ===="
	grep -E '^ *--- FAIL|_test\.go:[0-9]+: |WARNING: DATA RACE|^panic: |^fatal error: |panic: test timed out|^FAIL' "$log" | tail -n 80
fi
rm -f "$log" "$result"
exit "$status"
