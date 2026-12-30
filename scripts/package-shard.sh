#!/bin/sh
# Prints one shard of the module's Go packages, so parallel CI jobs can
# share their tests. internal/server is left out: scripts/test-shard.sh
# spreads its tests over jobs of their own. Packages are spread by their
# recorded durations (scripts/package-durations.txt: "<package> <seconds>"),
# longest first onto the least-loaded shard; a package without a duration
# counts as one second. Stale durations only unbalance the shards, never
# skip a package.
#
#   sh scripts/package-shard.sh INDEX TOTAL
#
# INDEX counts from 1, as GitLab's CI_NODE_INDEX does.
set -eu
index=$1 total=$2
durations=$(dirname "$0")/package-durations.txt
packages=$(go list ./...)
mine=$(echo "$packages" | grep -v '/internal/server$' | awk -v durations="$durations" '
	BEGIN {
		while ((getline line < durations) > 0) {
			split(line, f, " ")
			if (f[1] != "" && f[1] !~ /^#/) known[f[1]] = f[2] + 0
		}
	}
	{ print (($1 in known) ? known[$1] : 1), $1 }' |
	# By name on ties, so every shard computes the same split.
	LC_ALL=C sort -k1,1nr -k2,2 | awk -v index_="$index" -v total="$total" '
	{
		best = 1
		for (s = 2; s <= total; s++) if (load[s] + 0 < load[best] + 0) best = s
		load[best] += $1
		if (best == index_ + 0) print $2
	}')
if [ -z "$mine" ]; then
	echo "shard $index of $total has no packages" >&2
	exit 1
fi
echo "$mine"
