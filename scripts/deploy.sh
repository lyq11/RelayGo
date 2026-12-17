#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
umask 077
if [[ ! -e .env ]]; then
  command -v openssl >/dev/null
  for name in MYSQL_PASSWORD MODLES_KEY_SECRET MODLES_JWT_SECRET MODLES_ADMIN_PASSWORD; do
    value=$(openssl rand -hex 32)
    values+=("$name=$value")
  done
  (set -C; printf '%s\n' "${values[@]}" > .env)
fi
unset MYSQL_PASSWORD MODLES_KEY_SECRET MODLES_JWT_SECRET MODLES_ADMIN_PASSWORD
docker compose --env-file .env config --quiet
docker compose --env-file .env up -d --build
for ((i=0;i<60;i++)); do
  if curl -fsS --max-time 3 http://127.0.0.1:8081/healthz >/dev/null 2>&1; then
    echo 'RelayGo: http://127.0.0.1:8081/  Admin access: see DEPLOY.md. Initial password: MODLES_ADMIN_PASSWORD in .env'
    exit 0
  fi
  sleep 2
done
echo 'Gateway did not become healthy. Check docker compose logs gateway.' >&2
exit 1
