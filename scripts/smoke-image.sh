#!/bin/sh
# Smoke-tests a built image: its tools, and for the server a real start
# against PostgreSQL with a healthy /healthz.
#   scripts/smoke-image.sh server|agent|runner IMAGE [EXPECTED_VERSION] [EDITION]
# EDITION is a standalone app's edition (scripts/image-args.sh --edition):
# its image is a server image that leaves out Trivy, Helm, kubectl and
# omnictl (WeSecureIt's keeps Trivy), and that runs the edition when
# WMI_EDITION is not set.
set -eu
kind=$1 image=$2 want=${3:-} edition=${4:-}
run() { docker run --rm --entrypoint "$@"; }
check_version() {
  got=$1
  echo "version: $got"
  if [ -n "$want" ] && [ "$got" != "$want" ]; then
    echo "expected version $want" >&2
    exit 1
  fi
}

# The runner has no docker CLI: it never reaches a Docker engine.
if [ "$kind" != runner ]; then
  run docker "$image" --version
  run docker "$image" compose version
  run docker "$image" buildx version
fi

case $kind in
runner)
  check_version "$(run /usr/local/bin/wemanageit-worker "$image" -version)"
  run bwrap "$image" --version
  if run sh "$image" -c 'command -v docker' > /dev/null 2>&1; then
    echo "the runner image has a docker CLI" >&2
    exit 1
  fi
  # Every interpreter the image promises answers, under the names the
  # worker looks for (internal/worker: runtimes).
  run bash "$image" --version | head -n 1
  run sh "$image" -c 'echo "sh ok"'
  run python3 "$image" --version
  run node "$image" --version
  run perl "$image" -e 'print "perl $^V\n"'
  run lua5.4 "$image" -v
  run ruby "$image" --version
  run php "$image" --version | head -n 1
  # The worker runs as runner (uid 10002), not root.
  uid=$(docker run --rm --entrypoint /usr/local/bin/runner-entrypoint "$image" id -u)
  if [ "$uid" != 10002 ]; then
    echo "the runner works as uid $uid, want 10002" >&2
    exit 1
  fi
  echo "runner works as uid 10002"
  # Without a Core address the worker must stop with an error, not hang.
  if docker run --rm "$image" > /tmp/runner.log 2>&1; then
    echo "runner started without --url" >&2
    exit 1
  fi
  cat /tmp/runner.log
  ;;
agent)
  check_version "$(run /usr/local/bin/wemanageit-agent "$image" -version)"
  run sh "$image" -c 'echo "shell ok"'
  # Backup policies need restic 0.17 or later (its exit codes for a missing
  # repository and a wrong password).
  restic=$(run restic "$image" version)
  echo "$restic"
  case $restic in
  "restic 0.1"[0-6].*) echo "restic 0.17 or later required" >&2; exit 1 ;;
  esac
  # Without a Core address the agent must stop with an error, not hang.
  if docker run --rm "$image" > /tmp/agent.log 2>&1; then
    echo "agent started without -core" >&2
    exit 1
  fi
  cat /tmp/agent.log
  ;;
server)
  check_version "$(run wmi "$image" version)"
  run git "$image" --version
  run deno "$image" --version
  if [ -z "$edition" ]; then
    run trivy "$image" --version
  else
    # The full image's tools an app's image carries: Trivy for WeSecureIt,
    # whose Core scans for vulnerabilities (the Dockerfile's
    # edition-scanner target); none for the others.
    carries=
    case $edition in vulnerabilities) carries=trivy ;; esac
    for tool in trivy helm kubectl omnictl; do
      case " $carries " in
      *" $tool "*)
        run "$tool" "$image" --version
        continue
        ;;
      esac
      if run sh "$image" -c "command -v $tool" > /dev/null 2>&1; then
        echo "the $edition image has $tool, which only the full image carries" >&2
        exit 1
      fi
    done
    echo "full-image tools: ${carries:-none}"
  fi
  run bwrap "$image" --version
  run sh "$image" -c 'test -f /app/web/index.html && echo "web app ok"'
  name=wmi-smoke-$$
  docker network create "$name" > /dev/null
  cleanup() {
    docker logs "$name-server" > /tmp/server.log 2>&1 || true
    docker rm -f "$name-server" "$name-db" "$name-valkey" > /dev/null 2>&1 || true
    docker network rm "$name" > /dev/null 2>&1 || true
    rm -rf "${valkey_secret:-}"
  }
  trap cleanup EXIT
  valkey_state() {
    docker inspect -f 'valkey: state {{.State.Status}}, health {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}, exit code {{.State.ExitCode}}, out of memory {{.State.OOMKilled}}' "$name-valkey" >&2 || true
    docker logs --tail 20 "$name-valkey" >&2 || true
  }
  docker run -d --name "$name-db" --network "$name" -e POSTGRES_USER=wmi -e POSTGRES_PASSWORD=smoke -e POSTGRES_DB=wemanageit pgvector/pgvector:0.8.6-pg18-bookworm@sha256:2ba9ca5f2e7daa0f0e7723cba1ee9167bab54efd3640516a44ac1a928dd67e7a postgres -c max_locks_per_transaction=256 > /dev/null
  # Core requires Valkey. Start it the way compose.yaml's valkey service
  # does: the same pinned image (internal/selfupgrade.ValkeyImage), the
  # password from a root-owned 0600 secret written into a config file on a
  # tmpfs, no persistence, noeviction, the same capabilities and health
  # check. The Docker-in-Docker daemon cannot see a bind mount, so the
  # secret directory is copied in before the container starts.
  valkey_image=valkey/valkey:9.1.3-alpine@sha256:bf09d58e96d6b4524a15396b65b242bbe18beebbcc15a04d8ee75ddac62fae0b
  valkey_cmd="umask 077 && printf 'requirepass \"%s\"\\n' \"\$(cat /run/secrets/valkey_password)\" > /run/valkey/valkey.conf && chown valkey:valkey /run/valkey/valkey.conf && exec docker-entrypoint.sh valkey-server /run/valkey/valkey.conf --save '' --appendonly no --maxmemory 256mb --maxmemory-policy noeviction"
  valkey_secret=$(mktemp -d)
  printf 'smoke-valkey\n' > "$valkey_secret/valkey_password"
  chmod 0600 "$valkey_secret/valkey_password"
  docker create --name "$name-valkey" --network "$name" \
    --tmpfs /run/valkey:size=64k,mode=0755 \
    --security-opt no-new-privileges:true --cap-drop ALL \
    --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add SETGID --cap-add SETUID \
    --health-cmd 'REDISCLI_AUTH="$(cat /run/secrets/valkey_password)" valkey-cli ping | grep -q PONG' \
    --health-interval 1s --health-timeout 5s --health-retries 15 \
    "$valkey_image" sh -c "$valkey_cmd" > /dev/null
  docker cp "$valkey_secret" "$name-valkey:/run/secrets"
  docker start "$name-valkey" > /dev/null
  # Ready over TCP: the image's first start runs a temporary server on the
  # Unix socket only and then restarts, so the socket answers before the
  # database Core will reach does.
  db_ready=""
  for i in $(seq 90); do
    if docker exec "$name-db" pg_isready -h 127.0.0.1 -U wmi -d wemanageit > /dev/null 2>&1; then
      db_ready=yes
      break
    fi
    sleep 1
  done
  if [ -z "$db_ready" ]; then
    echo "the smoke test's database did not become ready:" >&2
    docker inspect -f 'state {{.State.Status}}, exit code {{.State.ExitCode}}, out of memory {{.State.OOMKilled}}' "$name-db" >&2 || true
    docker logs --tail 40 "$name-db" >&2 || true
    exit 1
  fi
  valkey_ready=""
  for i in $(seq 60); do
    if [ "$(docker inspect -f '{{.State.Health.Status}}' "$name-valkey" 2>/dev/null)" = healthy ]; then
      valkey_ready=yes
      break
    fi
    sleep 1
  done
  if [ -z "$valkey_ready" ]; then
    echo "the smoke test's Valkey did not become healthy:" >&2
    valkey_state
    exit 1
  fi
  # Start Core the way compose.yaml does, from a password file that belongs
  # to root with mode 0600, as a Compose file secret bind-mounted from the
  # host does: the entrypoint must give the wmi user a copy it can read. (A
  # bind mount would not reach the Docker-in-Docker daemon, so the file is
  # copied in before the container starts; docker cp makes it root's.) The
  # Valkey password reaches Core the same way.
  secret=$(mktemp)
  printf 'smoke\n' > "$secret"
  chmod 0600 "$secret"
  docker create --name "$name-server" --network "$name" -e DATABASE_HOST="$name-db:5432" -e DATABASE_SSLMODE=disable \
    -e DATABASE_PASSWORD_FILE=/run/db_password \
    -e VALKEY_ADDR="$name-valkey:6379" -e VALKEY_PASSWORD_FILE=/run/valkey_password "$image" > /dev/null
  docker cp "$secret" "$name-server:/run/db_password"
  rm -f "$secret"
  docker cp "$valkey_secret/valkey_password" "$name-server:/run/valkey_password"
  docker start "$name-server" > /dev/null
  health=""
  for i in $(seq 60); do
    health=$(docker exec "$name-server" wget -q -O - http://127.0.0.1:8080/healthz 2>/dev/null || true)
    [ -n "$health" ] && break
    sleep 1
  done
  docker logs "$name-server" 2>&1 | sed 's/\(setup token (required only once): \).*/\1<redacted>/'
  echo "healthz: $health"
  case $health in
  *'"status":"ok"'*) ;;
  *)
    echo "server did not become healthy" >&2
    docker inspect -f 'database: state {{.State.Status}}, exit code {{.State.ExitCode}}, out of memory {{.State.OOMKilled}}' "$name-db" >&2 || true
    docker logs --tail 20 "$name-db" >&2 || true
    valkey_state
    exit 1
    ;;
  esac
  # /healthz no longer reports the version to anonymous callers; the
  # image's own `wmi version` was checked above.
  case $health in *'"version"'*) echo "healthz reveals the version" >&2; exit 1 ;; esac
  docker exec "$name-server" wget -q -O - http://127.0.0.1:8080/ | grep -q '<div id="root">' && echo "web app served"
  docker logs "$name-server" 2>&1 | grep -q 'setup token' && echo "setup token issued"
  # The edition Core runs, which /api/auth/status names before sign-in:
  # the image's own without WMI_EDITION, full for the server image.
  status=$(docker exec "$name-server" wget -q -O - http://127.0.0.1:8080/api/auth/status)
  case $status in
  *"\"edition\":\"${edition:-full}\""*) echo "edition ${edition:-full}" ;;
  *)
    echo "Core does not run the ${edition:-full} edition: $status" >&2
    exit 1
    ;;
  esac
  # Core read a private copy, the original was left as it was, and Core runs
  # as wmi.
  if ! docker logs "$name-server" 2>&1 | grep -q 'cannot read DATABASE_PASSWORD_FILE (/run/db_password); Core reads a private copy'; then
    echo "the entrypoint did not copy the root-owned password file for wmi" >&2
    exit 1
  fi
  echo "password file copied for wmi"
  perms=$(docker exec "$name-server" stat -c '%u %a' /run/db_password)
  if [ "$perms" != "0 600" ]; then
    echo "the original password file is now $perms, want 0 600" >&2
    exit 1
  fi
  # Find Core by its command line and read its real uid from status. The
  # check used to stat /proc/$(pgrep -x wemanageit), which reads /proc
  # itself (root's) when pgrep matches nothing, and the owner of /proc/PID
  # is root for a process that is not dumpable; status reports the uid either
  # way, and an empty answer now fails as such.
  core_uid=$(docker exec "$name-server" sh -c 'pid=$(pgrep -f "^/app/wemanageit" | head -n 1); [ -n "$pid" ] && awk "/^Uid:/ { print \$2 }" /proc/$pid/status')
  if [ -z "$core_uid" ]; then
    echo "Core's process was not found" >&2
    docker exec "$name-server" ps -o pid,user,args >&2 || true
    exit 1
  fi
  if [ "$core_uid" != 10001 ]; then
    echo "Core runs as uid $core_uid, want 10001" >&2
    docker exec "$name-server" ps -o pid,user,args >&2 || true
    exit 1
  fi
  echo "Core runs as wmi"
  ;;
*)
  echo "usage: $0 server|agent|runner IMAGE [VERSION]" >&2
  exit 2
  ;;
esac
echo "$kind image ok"
