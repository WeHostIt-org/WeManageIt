#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
umask 077
mkdir -p .secrets
if [ ! -f .secrets/db_password ]; then
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > .secrets/db_password
fi
docker compose pull
docker compose up -d --wait
docker compose logs app
printf '\nOpen http://localhost:8080 and use the setup token above.\n'
