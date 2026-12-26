#!/usr/bin/env bash
# 由 proto/neuvoices/v1/*.proto 生成 Go 与 TypeScript 类型。
# 依赖：protoc（>= 3.20）、protoc-gen-go、web/node_modules/.bin/protoc-gen-ts_proto
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

GO_OUT="gen/go"
TS_OUT="web/src/gen"

mkdir -p "$GO_OUT" "$TS_OUT"

protoc \
  -I proto \
  --go_out="$GO_OUT" --go_opt=module=github.com/corecraft-io/neuvoices/gen/go \
  proto/neuvoices/v1/*.proto

if [ -x "web/node_modules/.bin/protoc-gen-ts_proto" ]; then
  protoc \
    -I proto \
    --plugin=protoc-gen-ts_proto=web/node_modules/.bin/protoc-gen-ts_proto \
    --ts_proto_out="$TS_OUT" \
    --ts_proto_opt=outputServices=false,esModuleInterop=true,forceLong=string,useOptionals=messages,useDate=false,env=browser \
    proto/neuvoices/v1/*.proto
  # 浏览器/打包器使用 bundler 解析：去掉 .js 后缀以便 Vite 直接引用
  find "$TS_OUT" -name '*.ts' -exec sed -i '' -e "s#\(from '\./[^']*\)\.js'#\1'#g" {} + 2>/dev/null || true
else
  echo "跳过 TypeScript 生成：先执行 (cd web && npm install) 安装 ts-proto" >&2
fi

echo "proto 生成完成：$GO_OUT, $TS_OUT"
