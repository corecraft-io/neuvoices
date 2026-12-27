# syntax=docker/dockerfile:1

# ---------- 前端构建 ----------
FROM node:22-bookworm-slim AS web-builder
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---------- libneutts + Go 服务构建（cgo 必须在 Linux 环境内编译） ----------
FROM golang:1.26-bookworm AS go-builder
RUN apt-get update \
    && apt-get install -y --no-install-recommends cmake build-essential git ca-certificates \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 首次构建会下载 ggml / ICU / pyopenjtalk 源码归档，需要网络
RUN bash ./scripts/build_lib.sh
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/neuvoicesd ./cmd/neuvoicesd \
    && CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/neuvoices ./cmd/neuvoices

# ---------- 运行镜像 ----------
FROM debian:bookworm-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl libstdc++6 libgomp1 tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 10001 --home-dir /app --shell /usr/sbin/nologin neuvoices \
    && mkdir -p /app/data /app/etc /app/bin /app/native/lib /app/assets /app/web \
    && chown -R neuvoices:neuvoices /app/data

WORKDIR /app
COPY --from=go-builder /out/neuvoicesd /app/bin/neuvoicesd
COPY --from=go-builder /out/neuvoices /app/bin/neuvoices
COPY --from=go-builder /src/native/lib /app/native/lib
COPY --from=go-builder /src/assets /app/assets
COPY etc/neuvoices.docker.yaml /app/etc/neuvoices.yaml
COPY --from=web-builder /src/web/dist /app/web/dist

ENV LD_LIBRARY_PATH=/app/native/lib
EXPOSE 8888
VOLUME ["/app/data"]
USER neuvoices

ENTRYPOINT ["/app/bin/neuvoicesd", "-f", "/app/etc/neuvoices.yaml"]
