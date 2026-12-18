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
#
# With TEST_BINARY set to a test binary built beforehand for PACKAGE
# (go test -c), the shard runs that binary in the package's folder, as
# go test does, and needs neither Go's build cache nor a compiler; the
# flags after TOTAL are then the binary's own (-test.timeout 50m).
#
#   TEST_BINARY=dist/server-race.test sh scripts/test-shard.sh ./internal/server 2 8 -test.timeout 50m
#
# With TEST_LOG_DIR set, the shard's full verbose log and the measured
# duration of each of its tests (in test-durations.txt's form) are written
# there as shard-INDEX.log and durations-INDEX.txt; CI keeps them as
# artifacts, so the durations file can be refreshed from measured CI times.
set -eu
pkg=$1 index=$2 total=$3
shift 3
durations=$(dirname "$0")/test-durations.txt

# The test names come from the package's test files: listing them with
# go test -list would build and link the test binary a second time. With a
# prebuilt binary, the files are read directly, without loading the module.
binary=${TEST_BINARY:-}
if [ -n "$binary" ]; then
	case $binary in /*) ;; *) binary=$(pwd)/$binary ;; esac
	[ -x "$binary" ] || { echo "TEST_BINARY $binary is not an executable file" >&2; exit 1; }
	files=$(ls "$pkg"/*_test.go)
else
	files=$(go list -f '{{range .TestGoFiles}}{{$.Dir}}/{{.}} {{end}}{{range .XTestGoFiles}}{{$.Dir}}/{{.}} {{end}}' "$pkg")
fi
tests=$(sed -nE 's/^func (Test[A-Za-z0-9_]*)\([A-Za-z_]+ \*testing\.T\).*/\1/p' $files | sort -u)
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

# The run is verbose, for each test's duration, but Core's own log lines
# would bury the job's log: it shows each test's result as it ends and,
# after a failure, the output of the tests that failed. The failures are
# repeated at the end, which is what people read first.
dir=${TEST_LOG_DIR:-}
if [ -n "$dir" ]; then
	mkdir -p "$dir"
	log=$dir/shard-$index.log
else
	log=$(mktemp)
fi
result=$(mktemp)
echo 1 >"$result"
{
	status=0
	if [ -n "$binary" ]; then
		# go test runs a package's tests in its folder, so relative paths
		# (testdata, ../../deploy) resolve the same way.
		(cd "$pkg" && "$binary" -test.v -test.paniconexit0 -test.run "^($mine)\$" "$@") 2>&1 || status=$?
	else
		go test "$@" -v -run "^($mine)\$" "$pkg" 2>&1 || status=$?
	fi
	echo "$status" >"$result"
} | tee "$log" | { grep --line-buffered -E '^(--- [A-Z]+: |ok|FAIL|panic: )' || true; }
status=$(cat "$result")
if [ -n "$dir" ]; then
	sed -nE 's/^--- [A-Z]+: (Test[A-Za-z0-9_]+) \(([0-9.]+)s\)/\1 \2/p' "$log" | sort >"$dir/durations-$index.txt"
fi
if [ "$status" != 0 ]; then
	echo
	echo "==== Output of the tests that failed in shard $index of $total ===="
	# Tests run one at a time, so a test's output lies between its RUN line
	# and its result; a test that never ended (a panic or the timeout)
	# leaves its output at the end of the log.
	failed=$(mktemp)
	awk '/^=== RUN   Test[^\/]*$/ { buf = ""; inside = 1 }
		inside { buf = buf $0 "\n" }
		/^--- FAIL: Test/ { printf "%s", buf; inside = 0; buf = "" }
		/^--- (PASS|SKIP): Test/ { inside = 0; buf = "" }
		END { if (inside) printf "%s", buf }' "$log" >"$failed"
	tail -n 600 "$failed"
	echo
	echo "==== What failed in shard $index of $total (go test exit $status) ===="
	# Only the failed tests' lines: with -v the log also holds the skips and
	# t.Log lines of the tests that passed.
	{
		grep -E '^ *--- FAIL|_test\.go:[0-9]+: |WARNING: DATA RACE|^panic: |^fatal error: |panic: test timed out' "$failed"
		grep -E '^FAIL' "$log"
	} | tail -n 80
	rm -f "$failed"
fi
[ -n "$dir" ] || rm -f "$log"
rm -f "$result"
exit "$status"
