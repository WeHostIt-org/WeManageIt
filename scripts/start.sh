#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
umask 077
mkdir -p .secrets
for secret in db_password valkey_password; do
  if [ ! -f .secrets/$secret ]; then
    od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > .secrets/$secret
  fi
done
docker compose pull
docker compose up -d --wait
docker compose logs app
printf '\nOpen https://localhost:9387 and use the setup token above.\n'
printf 'Core serves HTTPS with its own certificate authority: download it in Settings > HTTPS\n'
printf 'and trust it on your devices once, or set TLS_ACME_DOMAINS for a certificate from Let'"'"'s Encrypt.\n'
