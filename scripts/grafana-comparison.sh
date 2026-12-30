#!/bin/sh
# Starts a fresh Core and compares it with a running Grafana and Prometheus
# (web/tests/grafana-comparison.mjs, docs/GRAFANA-COMPARISON.md).
#
#   docker run -d --network host prom/prometheus --config.file=/etc/prometheus/prometheus.yml --web.enable-remote-write-receiver
#   docker run -d --network host -e GF_AUTH_ANONYMOUS_ENABLED=true -e GF_AUTH_ANONYMOUS_ORG_ROLE=Admin grafana/grafana
#   go build -o dist/core ./cmd/server && go build -o dist/parity ./cmd/parity
#   CORE=dist/core WEB_DIR=$PWD/web/dist WMI_PARITY=$PWD/dist/parity \
#     DATABASE_URL=... VALKEY_ADDR=... VALKEY_PASSWORD=... \
#     GRAFANA_URL=http://127.0.0.1:3000 PROMETHEUS_URL=http://127.0.0.1:9090 \
#     sh scripts/grafana-comparison.sh --report ../docs/GRAFANA-COMPARISON.md
#
# The database must be empty. Results and screenshots go to WMI_TEST_OUT.
set -eu

: "${CORE:?the built server}" "${WEB_DIR:?the built web app}" "${DATABASE_URL:?an empty database}"
core=$(cd "$(dirname "$CORE")" && pwd)/$(basename "$CORE")
work=$(mktemp -d)
mkdir "$work/data"
head -c 32 /dev/urandom | base64 >"$work/master.key"
chmod 600 "$work/master.key"
pid=
trap '[ -z "$pid" ] || kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT INT TERM

(
	cd "$work"
	TLS=off LISTEN_ADDR=127.0.0.1:${CORE_PORT:-8099} DATA_DIR=$work/data MASTER_KEY_FILE=$work/master.key exec "$core"
) >"$work/log" 2>&1 &
pid=$!
token=
i=0
while [ -z "$token" ]; do
	i=$((i + 1))
	if [ "$i" -gt 180 ] || ! kill -0 "$pid" 2>/dev/null; then
		echo "Core did not start:" >&2
		tail -n 20 "$work/log" >&2
		exit 1
	fi
	sleep 1
	token=$(sed -n 's/.*setup token (required only once): \([a-f0-9]*\).*/\1/p' "$work/log" | head -n 1)
done

cd "$(dirname "$0")/../web"
WMI_BASE_URL=http://127.0.0.1:${CORE_PORT:-8099} WMI_SETUP_TOKEN=$token node tests/grafana-comparison.mjs "$@"
