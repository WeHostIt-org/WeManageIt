#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
umask 077
mkdir -p .secrets
if [ ! -f .secrets/db_password ]; then
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > .secrets/db_password
fi
# The bundled runner's worker group token, which Core enrolls it with.
if [ ! -f .secrets/runner_token ]; then
  printf 'wmw_%s' "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" > .secrets/runner_token
fi
docker compose pull
docker compose up -d --wait
docker compose logs app
printf '\nOpen https://localhost:9387 and use the setup token above.\n'
printf 'Core serves HTTPS with its own certificate authority: download it in Settings > HTTPS\n'
printf 'and trust it on your devices once, or set TLS_ACME_DOMAINS for a certificate from Let'"'"'s Encrypt.\n'
