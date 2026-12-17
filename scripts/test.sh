#!/usr/bin/env bash
# 验收测试脚本（F09）：后端 Go 测试 + 前端 Vitest 测试。
# 要求提供独立的 MySQL 测试库；缺 DSN 直接失败，不允许"跳过集成测试仍算通过"。
#
# 用法：
#   MODLES_TEST_DSN='root@tcp(127.0.0.1:3306)/modles_test?parseTime=true&loc=Local&charset=utf8mb4' \
#     bash scripts/test.sh
#
# 可选环境变量：
#   SKIP_WEB=1   只跑后端测试
#   WEB_ARGS     传给 vitest 的额外参数，如 "--coverage"
#
# 注意：测试会 TRUNCATE 业务表，脚本强制要求库名包含 "test"。
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ -z "${MODLES_TEST_DSN:-}" ]]; then
  echo "必须设置 MODLES_TEST_DSN 指向独立测试库（测试会清空业务表）" >&2
  exit 1
fi

DBNAME="$(printf '%s' "$MODLES_TEST_DSN" | sed -E 's#^.*[)/]([^/?]+).*$#\1#')"
if [[ "$DBNAME" != *test* ]]; then
  echo "MODLES_TEST_DSN 指向的库名是 '$DBNAME'，必须包含 test（测试会清空数据）" >&2
  exit 1
fi

# 让测试在缺少数据库时失败而不是 Skip
export MODLES_TEST_REQUIRED=1

echo "==> 后端：go vet + go test -race"
go vet ./...
# httpapi 和 relay 的集成测试会清空同一个测试库，必须按包串行执行。
go test -p 1 ./... -count=1 -race "$@"

# ---- 前端自动化测试（Vitest + @vue/test-utils + jsdom）----
if [[ "${SKIP_WEB:-0}" == "1" ]]; then
  echo "==> 前端：SKIP_WEB=1，跳过"
elif [[ ! -d web/node_modules ]]; then
  echo "web/node_modules 不存在：请先在 web/ 目录执行 npm ci（或 npm install）后再跑验收" >&2
  exit 1
else
  # Git Bash 下让 npm 沿用 Bash，避免 cmd.exe 解析 Windows 的 .cmd 包装脚本。
  if [[ "${OSTYPE:-}" == msys* && -z "${npm_config_script_shell:-}" ]]; then
    export npm_config_script_shell="$(cygpath -w "$BASH")"
  fi
  echo "==> 前端：TypeScript 类型检查"
  (cd web && npm run typecheck)
  echo "==> 前端：vitest run"
  # shellcheck disable=SC2086
  (cd web && npm test -- ${WEB_ARGS:-})
fi

echo "==> 全部测试通过"
