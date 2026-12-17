#!/usr/bin/env bash
# Local review only. Running with no arguments builds but does not connect to a database.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
case "${1:-build}" in
  build)
    if [[ "$OSTYPE" == msys* && -z "${npm_config_script_shell:-}" ]]; then
      export npm_config_script_shell="$(cygpath -w "$BASH")"
    fi
    (cd web && npm ci && npm run build)
    mkdir -p bin
    go build -trimpath -o bin/gateway ./cmd/gateway
    go build -trimpath -o bin/migrate ./cmd/migrate
    printf 'Built %s/bin/{gateway,migrate}\n' "$PWD"
    ;;
  run)
    : "${MODLES_DSN:?Set MODLES_DSN to a separate local review database (startup runs migrations)}"
    : "${MODLES_JWT_SECRET:?Set a local JWT secret}"
    : "${MODLES_KEY_SECRET:?Set a local key secret}"
    : "${MODLES_ADMIN_PASSWORD:?Set a local initial admin password}"
    export MODLES_ENV=dev
    export MODLES_ADDR="127.0.0.1:${RELAYGO_RELAY_PORT:-8080}"
    export MODLES_ADMIN_ADDR="127.0.0.1:${RELAYGO_ADMIN_PORT:-8081}"
    export MODLES_STATIC_DIR=''
    [[ -x bin/gateway ]] || { echo 'Build first: bash scripts/deploy-local.sh build' >&2; exit 1; }
    exec ./bin/gateway -config config.example.yaml
    ;;
  *) echo 'Usage: bash scripts/deploy-local.sh [build|run]' >&2; exit 2 ;;
esac
