#!/usr/bin/env bash
# 一键构建并打包 Linux 部署产物（tar.gz）。
# 说明：产物包含 cgo 编译的服务端与 libneutts 动态库，必须在 Linux 主机或 Linux 容器中执行。
#   - 模型文件（约 225MB）不随包分发，需单独放到服务器 /opt/neutts-mini-1
#   - 前端若已构建（web/dist/index.html 存在）则复用，否则自动 npm ci && npm run build
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

GOOS="$(go env GOOS)"
GOARCH="$(go env GOARCH)"
if [ "$GOOS" != "linux" ]; then
  echo "错误：当前系统为 ${GOOS}，部署包需在 Linux 主机或 Linux 容器中构建（cgo 与 libneutts 需在 Linux 上编译）。" >&2
  echo "      可改用 Docker：docker build -t neuvoices .（详见 README 部署章节）" >&2
  exit 1
fi

VERSION="$(sed -n 's/^const version = "\(.*\)"/\1/p' cmd/neuvoices/main.go)"
if [ -z "$VERSION" ]; then
  echo "错误：无法从 cmd/neuvoices/main.go 解析版本号" >&2
  exit 1
fi

echo "==> 1/4 构建 libneutts"
./scripts/build_lib.sh

echo "==> 2/4 构建后端与 CLI"
mkdir -p bin
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o bin/neuvoicesd ./cmd/neuvoicesd
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o bin/neuvoices ./cmd/neuvoices

echo "==> 3/4 构建前端"
if [ ! -f web/dist/index.html ]; then
  (cd web && npm ci && npm run build)
fi

NAME="neuvoices-$VERSION-$GOOS-$GOARCH"
STAGE="$ROOT/dist/$NAME"
echo "==> 4/4 组装部署包 $NAME"
rm -rf "$STAGE"
mkdir -p "$STAGE"/{bin,native/lib,etc,deploy,assets,web}

cp bin/neuvoicesd bin/neuvoices "$STAGE/bin/"
cp native/lib/libneutts.* "$STAGE/native/lib/"
cp -R assets/voices assets/neutts-data "$STAGE/assets/"
cp -R web/dist "$STAGE/web/dist"
cp etc/neuvoices.yaml "$STAGE/etc/neuvoices.yaml"
cp etc/neuvoices.prod.yaml "$STAGE/etc/neuvoices.prod.yaml"
cp .env.example "$STAGE/.env.example"
cp deploy/nginx.conf deploy/neuvoices.service "$STAGE/deploy/"
cp README.md LICENSE "$STAGE/"

tar -C "$ROOT/dist" -czf "$ROOT/dist/$NAME.tar.gz" "$NAME"
rm -rf "$STAGE"

echo "打包完成：$ROOT/dist/$NAME.tar.gz"
echo "部署提示："
echo "  1) scp dist/$NAME.tar.gz 服务器:/opt/ && ssh 服务器 'tar -C /opt -xzf /opt/$NAME.tar.gz && mv /opt/$NAME /opt/neuvoices'"
echo "  2) 模型目录放到 /opt/neutts-mini-1（三个 .gguf + japanese/ + config.json）"
echo "  3) cp /opt/neuvoices/etc/neuvoices.prod.yaml /opt/neuvoices/etc/neuvoices.yaml；填写 .env 并安装 deploy/neuvoices.service"
echo "  4) 配置 Nginx/Caddy 反代并签发 HTTPS 证书（参考 deploy/nginx.conf）"
