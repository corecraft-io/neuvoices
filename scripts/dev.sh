#!/usr/bin/env bash
# 一键本地启动：确保 libneutts、依赖与前端依赖就绪，然后同时启动后端与 Vite。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

LIB_PATH="$ROOT/native/lib/libneutts.$( [ "$(uname)" = "Darwin" ] && echo dylib || echo so )"
if [ ! -f "$LIB_PATH" ]; then
  echo "==> 构建 libneutts"
  ./scripts/build_lib.sh
fi

echo "==> 构建后端"
go build -o bin/neuvoicesd ./cmd/neuvoicesd

if [ ! -d web/node_modules ]; then
  echo "==> 安装前端依赖"
  (cd web && npm install)
fi

# 加载仓库根目录 .env（OAuth 凭据、API Key 等）；已存在的环境变量优先
if [ -f "$ROOT/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$ROOT/.env"
  set +a
fi

# 本地开发默认密钥（可通过环境变量覆盖）
export NEUVOICES_JWT_SECRET="${NEUVOICES_JWT_SECRET:-dev-insecure-secret-change-me}"

echo "==> 启动后端 http://127.0.0.1:8888"
./bin/neuvoicesd &
SERVER_PID=$!
cleanup() {
  kill "$SERVER_PID" 2>/dev/null || true
  wait "$SERVER_PID" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

echo "==> 启动前端 http://127.0.0.1:5173（Ctrl+C 结束）"
cd web
npm run dev
