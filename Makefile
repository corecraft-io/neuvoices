SHELL := /bin/bash
ROOT := $(shell pwd)
export PATH := $(HOME)/go/bin:$(PATH)

.PHONY: all lib proto server cli web-install web-build dev test vet smoke-cli clean

all: lib proto server cli web-build

## 构建 libneutts 动态库（输出到 native/lib，供 cgo 链接）
lib:
	./scripts/build_lib.sh

## 由 proto 生成 Go 与 TypeScript 类型
proto:
	./scripts/gen_proto.sh

## 构建后端服务
server: lib
	go build -o bin/neuvoicesd ./cmd/neuvoicesd

## 构建 CLI
cli: lib
	go build -o bin/neuvoices ./cmd/neuvoices

web-install:
	cd web && npm install

web-build: web-install
	cd web && npm run build

## 一键本地启动：libneutts + 后端(127.0.0.1:8888) + 前端开发服务(127.0.0.1:5173)
dev:
	./scripts/dev.sh

test:
	go test ./...

vet:
	go vet ./...

smoke-cli: cli
	./scripts/smoke_cli.sh

clean:
	rm -rf bin web/dist data
