# Neuvoices

基于 **NeuTTS Mini 1** 的本地语音生成体验站：Vue 3 前端 + Go（go-zero）后端 + Go CLI，后端与 CLI 通过 **cgo 直接调用 libneutts**（无需 Python / PyTorch），纯 CPU 即可运行。

## 能力

- **流式合成**：WebSocket 边生成边播放（首块延迟通常 < 100ms），支持中途取消
- **词级时间戳**：播放时钟驱动高亮；返回的是模型实际读音（数字展开 / 中文拼音 / 日文假名）
- **音色克隆**：上传 5~8 秒 WAV + 文字稿创建音色，保存在本地文件，按用户隔离
- **内置 22 个音色 / 9 种语言**：en、fr、de、es、pt、it、ko、zh、ja
- **Google / GitHub OAuth 登录**（自建薄层 OAuth2 + HttpOnly JWT Cookie + SQLite 两表）；本地开发可用 `DevLogin` 一键登录
- **CLI 工具**：离线直接生成 WAV（单条 / 批量 txt·jsonl / 流式 / 克隆）
- **最小数据设计**：仅登录的 `users` / `oauth_identities` 落库；生成历史只保存在页面内存，克隆音色存为本地 `.mtv` + sidecar `.json`

## 架构

```
Vue 3 + TS + Vite (web/, :5173)
  /login /auth/callback /studio /voices
  Pinia + Naive UI + AudioWorklet 流式播放
        │  REST(protojson) + WS(protobuf 二进制帧)
        ▼
neuvoicesd（Go，go-zero rest，:8888）
  handler ── service ──┬── internal/tts (cgo) ── native/lib/libneutts
                       ├── internal/auth（OAuth2 + JWT + SQLite）
                       └── internal/voice（内置/克隆音色文件管理）
                              ▲
                              │ 共用 internal/tts
                     neuvoices CLI（离线合成 / 克隆）
```

接口契约由 [`proto/neuvoices/v1`](proto/neuvoices/v1) 唯一声明，生成 Go 与 TypeScript 类型：

- REST 请求/响应体：`protojson`（字段名 camelCase）
- WebSocket `GET /api/v1/ws/synthesize`：每帧为 `WsClientMessage` / `WsServerMessage` 的 protobuf 二进制
  时序：`SessionStarted → (WordTimings? + AudioChunk)+ → Done | Error`；客户端可发 `Cancel`

REST 路由：`GET /api/v1/health`、`GET /api/v1/auth/providers`、`GET /api/v1/auth/{provider}/login`、`GET /api/v1/auth/{provider}/callback`、`GET /api/v1/auth/me`、`POST /api/v1/auth/logout`、`POST /api/v1/auth/dev-login`、`GET /api/v1/voices`、`POST /api/v1/voices/clone`、`GET /api/v1/ws/synthesize`。

## 目录结构

```
neuvoices/
├── proto/neuvoices/v1/        # protobuf 协议定义（唯一接口契约）
├── gen/go/                    # 生成的 Go 类型（提交入库）
├── cmd/
│   ├── neuvoicesd/            # 后端服务入口
│   └── neuvoices/             # CLI 入口
├── internal/
│   ├── tts/                   # cgo 封装 libneutts（整段/流式/取消/克隆 + WAV 编解码）
│   ├── auth/                  # SQLite 存储、JWT 会话、Google/GitHub OAuth2
│   ├── voice/                 # 内置音色元数据 + 克隆音色文件存储
│   ├── config/                # YAML 配置 + ${ENV} 展开 + 默认值
│   └── server/                # go-zero 路由、HTTP/WS handler、集成测试
├── web/                       # Vue 3 + TS + Vite 前端（含生成的 src/gen TS 类型）
├── runtime/                   # neuphonic/neutts 子模块（只用到 runtime/ 构建 libneutts）
├── native/lib/                # libneutts 构建产物（gitignore，由 make lib 生成）
├── assets/voices/             # 22 个内置音色 .mtv + voices.json（含 VOICES.md 许可说明）
├── assets/neutts-data/        # 文本前端数据（中文 G2P 等，来自 neutts 包）
├── etc/neuvoices.yaml         # 服务配置（本地开发）
├── etc/neuvoices.docker.yaml  # 容器内配置模板
├── deploy/                    # nginx.conf / neuvoices.service（systemd）部署示例
├── scripts/                   # build_lib.sh / gen_proto.sh / dev.sh / smoke_cli.sh / package.sh
├── Dockerfile / docker-compose.yml / .dockerignore
├── data/                      # 运行时生成（gitignore）：neuvoices.db、voices/<userId>/…
└── Makefile
```

## 环境要求

- macOS（arm64）或 Linux（x86-64 / arm64），支持 cgo 的 C/C++ 工具链（Xcode CLT / gcc、clang）
- Go **1.26+**
- Node.js 20+（前端）
- CMake ≥ 3.20（构建 libneutts；首次构建会下载 ICU 源码，需要网络）
- `protoc` + `protoc-gen-go`（仅修改 `proto/` 后重新生成时需要；生成物已入库）
- 模型目录（默认 `../neutts-mini-1`），包含：
  - `neutts-backbone-q8_0.gguf`
  - `neutts-decoder-q8_0.gguf`
  - `neutts-voice-encoder-q8_0.gguf`（音色克隆用）
  - `japanese/`（102MB，日语支持需要）

  模型可从 Hugging Face `neuphonic/neutts-mini-1` 获取（gated 仓库，需登录并同意条款）；服务端通过配置 `TTS.ModelDir` 指定（CLI 可用环境变量 `NEUVOICES_MODEL_DIR` 覆盖）。

## 快速开始

```bash
cd neuvoices

# 1) 拉取 runtime 子模块（libneutts 源码）
git submodule update --init --recursive

# 2) 构建 libneutts（输出 native/lib/libneutts.{dylib,so}）
make lib

# 3) 一键启动：构建后端 + 启动后端(:8888) + 启动前端(:5173)
NEUVOICES_JWT_SECRET=dev-insecure-secret-change-me make dev
```

打开 **http://127.0.0.1:5173**（请使用 `127.0.0.1` 而不是 `localhost`，保证与 OAuth 回调共用 Cookie 主机）。

- 默认配置 `etc/neuvoices.yaml` 开启了 `Auth.DevLogin: true`（仅 127.0.0.1 可访问），登录页会出现“一键本地开发登录”；生产环境请关闭。
- 前端开发服务器把 `/api`（含 WebSocket 升级）代理到 `http://127.0.0.1:8888`。

### 分别启动

```bash
# 后端
go build -o bin/neuvoicesd ./cmd/neuvoicesd
NEUVOICES_JWT_SECRET=dev-insecure-secret-change-me ./bin/neuvoicesd

# 前端
cd web && npm install && npm run dev

# 生产构建前端
cd web && npm run build   # 输出 web/dist
```

### 配置 Google / GitHub 登录

1. **Google**（Google Cloud Console → OAuth 2.0 Client ID，Web 应用）
   - Authorized redirect URI：`http://127.0.0.1:8888/api/v1/auth/google/callback`
   - 设置环境变量：`GOOGLE_CLIENT_ID`、`GOOGLE_CLIENT_SECRET`
2. **GitHub**（Settings → Developer settings → OAuth Apps）
   - Authorization callback URL：`http://127.0.0.1:8888/api/v1/auth/github/callback`
   - 设置环境变量：`GITHUB_CLIENT_ID`、`GITHUB_CLIENT_SECRET`
3. 启动前导出（示例见 `.env.example`）：

```bash
export NEUVOICES_JWT_SECRET='请换成强随机值'
export GOOGLE_CLIENT_ID=... GOOGLE_CLIENT_SECRET=...
export GITHUB_CLIENT_ID=... GITHUB_CLIENT_SECRET=...
./bin/neuvoicesd
```

未配置凭据的提供方：登录页对应按钮禁用并提示；直接访问 `/api/v1/auth/{provider}/login` 返回 `503 PROVIDER_NOT_CONFIGURED`。

Cookie 主机说明：会话 Cookie 是 host-only Cookie（不带 Domain），浏览器对同一主机的不同端口共享 Cookie。因此开发时后端 `FrontendURL` / `CallbackBaseURL` 默认都用 `127.0.0.1`；上线时把 `Auth.FrontendURL` 改为你的 https 域名并设置 `Auth.CallbackBaseURL` 为对外地址即可（`CookieSecure` 留空会根据 https 自动开启）。

### 配置项（`etc/neuvoices.yaml`，支持 `${ENV}` 展开）

| 配置 | 默认 | 说明 |
| --- | --- | --- |
| `Host` / `Port` | `127.0.0.1` / `8888` | 后端监听地址 |
| `WebDir` | `./web/dist` | 前端构建产物目录；存在 `index.html` 时由 Go 服务直接托管（SPA 回退），两侧同源免配置静态服务器 |
| `Auth.JwtSecret` | 必填（`${NEUVOICES_JWT_SECRET}`） | 会话 JWT 签名密钥 |
| `Auth.CookieName` / `SessionTTLHours` | `nv_session` / `168` | 会话 Cookie 与有效期 |
| `Auth.FrontendURL` | `http://127.0.0.1:5173` | 登录后跳转的前端地址 |
| `Auth.CallbackBaseURL` | `http://127.0.0.1:8888` | 拼 OAuth 回调地址 |
| `Auth.DevLogin` | `true`（仅示例配置） | 本地开发一键登录，生产请关闭 |
| `TTS.ModelDir` | `../neutts-mini-1` | 模型目录 |
| `TTS.VoicesDir` | `./assets/voices` | 内置音色目录 |
| `TTS.FrontendDataDir` | `./assets/neutts-data` | 文本前端数据目录 |
| `TTS.DataDir` | `./data` | SQLite 与克隆音色存放目录 |
| `TTS.Threads` / `TTS.NeuralEngine` | `0` / `background` | 线程数与 Apple Neural Engine 模式（`background`/`wait`/`off`） |
| `TTS.MaxTextChars` | `600` | 单次合成文本上限（约 30 秒） |
| `TTS.QueueSize` | `4` | 引擎忙时允许排队的请求数，超出返回 `BUSY` |

服务配置路径可用 `--f` 或环境变量 `NEUVOICES_CONFIG` 指定。

## 部署

服务端已内置静态托管：只要 `WebDir`（默认 `./web/dist`）下存在 `index.html`，单个 `neuvoicesd` 进程即可同时提供前端页面、REST 与 WebSocket，前面只需一层反向代理负责 HTTPS。

> 注意：`libneutts` 与 `neuvoicesd` 含 cgo 原生代码，部署包必须在 **Linux** 上构建（macOS 产物不能直接在 Linux 运行）；模型文件不随包分发，需单独拷贝到服务器（约 225MB）。

### 方式一：tar 包 + systemd + Nginx（传统服务器）

```bash
# 在 Linux 机器（或 Linux 容器）上执行
make package        # 等价于 ./scripts/package.sh，输出 dist/neuvoices-<version>-linux-amd64.tar.gz
```

部署到服务器：

```bash
scp dist/neuvoices-*.tar.gz user@server:/opt/
ssh user@server
sudo tar -C /opt -xzf /opt/neuvoices-*.tar.gz && sudo mv /opt/neuvoices-<version>-linux-amd64 /opt/neuvoices
# 模型放到 /opt/neutts-mini-1（三个 .gguf + japanese/ + config.json）

cd /opt/neuvoices
cp .env.example .env && chmod 600 .env   # 填写 JWT 密钥与 OAuth 凭据
vim etc/neuvoices.yaml
#   必改：Auth.FrontendURL=https://voice.example.com
#         Auth.CallbackBaseURL=https://voice.example.com
#         Auth.DevLogin=false
#         TTS.ModelDir=/opt/neutts-mini-1
#         TTS.DataDir=/var/lib/neuvoices（或保持 ./data 并 chown）

sudo useradd -r -s /usr/sbin/nologin neuvoices
sudo mkdir -p /opt/neuvoices/data && sudo chown -R neuvoices:neuvoices /opt/neuvoices/data
sudo cp deploy/neuvoices.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now neuvoices
sudo cp deploy/nginx.conf /etc/nginx/conf.d/neuvoices.conf   # 改域名与证书路径
sudo nginx -t && sudo systemctl reload nginx
curl -s https://voice.example.com/api/v1/health
```

OAuth 后台回调地址改为 `https://voice.example.com/api/v1/auth/{google,github}/callback`。证书可用 `certbot --nginx -d voice.example.com`。

### 方式二：Docker Compose

```bash
# 0) 确保 runtime 子模块已拉取（首次克隆需要）
git submodule update --init --recursive

# 1) 模型放到仓库根目录 ./models（已在 .gitignore 与 .dockerignore 中）
mkdir -p models && cp ../neutts-mini-1/*.gguf ../neutts-mini-1/config.json models/ && cp -R ../neutts-mini-1/japanese models/

# 2) 环境变量
cp .env.example .env   # 至少设置 NEUVOICES_JWT_SECRET；生产再设置域名与 OAuth 凭据

# 3) 构建并启动（首次构建会编译 libneutts，需要网络与数分钟）
make docker-up         # 等价于 docker compose up -d --build

# 4) 前置 Nginx/Caddy 提供 HTTPS，反代到 127.0.0.1:8888（参考 deploy/nginx.conf）
```

- 容器配置模板见 `etc/neuvoices.docker.yaml`（镜像内为 `/app/etc/neuvoices.yaml`），`WebDir=/app/web/dist`，`ModelDir=/models`，`DataDir=/app/data`
- 若对外域名为 `https://voice.example.com`，在 `.env` 设置 `NEUVOICES_FRONTEND_URL=https://voice.example.com`、`NEUVOICES_CALLBACK_BASE_URL=https://voice.example.com`（默认 `http://127.0.0.1:8888` 仅适合本地验证）
- 登录库与克隆音色持久化在命名卷 `neuvoices-data`（挂载到 `/app/data`）；内置健康检查请求 `/api/v1/health`
- 镜像包含 `bin/neuvoices` CLI，可用 `docker compose exec neuvoices /app/bin/neuvoices --help`

### 单进程内网试跑（不配 Nginx）

```bash
cd /opt/neuvoices && set -a && source .env && set +a
./bin/neuvoicesd -f etc/neuvoices.yaml     # 直接访问 http://服务器:8888（需把 Host 改为 0.0.0.0）
```

## CLI 用法

```bash
make cli        # 输出 bin/neuvoices（需先 make lib）
./bin/neuvoices --help
```

公共 flag：`--model-dir`、`--voices-dir`、`--frontend-data-dir`、`--data-dir`、`--threads`、`--neural-engine background|wait|off`、`--seed`（默认自动发现 `./models`、`../neutts-mini-1` 等路径，也可用环境变量 `NEUVOICES_MODEL_DIR` 等覆盖）。

```bash
# 单条
./bin/neuvoices synth --text "Hello from the CLI." --voice amelia --language en --output out/hello.wav

# 流式（边生成边写 WAV，打印每块到达时间与首块延迟）
./bin/neuvoices synth --text "Streaming output arrives in pieces." --voice amelia --stream --output out/stream.wav

# 批量：纯文本文件（每行一句）
./bin/neuvoices synth --input texts.txt --voice mei --language zh --out-dir out/batch

# 批量：JSONL（每行 {"text","voice","language","output","seed"}，可逐条覆盖）
./bin/neuvoices synth --input jobs.jsonl --out-dir out/batch

# 列出内置与克隆音色
./bin/neuvoices voices            # 或 --json

# 克隆音色（WAV + 逐字文字稿）并试听
./bin/neuvoices clone --name my_voice --audio ref.wav \
  --transcript "Exactly what is said in the recording." --say "This is my cloned voice."

# 复用已保存的 .mtv（无需 voice encoder）
./bin/neuvoices clone --name my_voice --audio data/voices/local/my_voice.mtv \
  --transcript "Exactly what is said in the recording." --say "Reused voice file."
```

- 批量默认命名：`<out-dir>/<序号4位>_<lang>_<voice>.wav`（未指定音色时为 `default`）
- 批量中单条失败不会中断后续任务，最终退出码 `1`；参数/模型/配置错误退出码 `2`
- CLI 克隆音色默认保存到 `<data-dir>/voices/local/<name>.mtv` + 同名 `.json` sidecar

## 测试与验证

```bash
make vet         # go vet ./...
make test        # go test ./...（internal/tts、internal/auth、internal/config、internal/server 集成测试）
make smoke-cli   # CLI 烟雾测试：单条/流式/批量/失败隔离/克隆复用/退出码
cd web && npm run build   # vue-tsc 类型检查 + vite 构建
```

已验证项：

- `internal/tts`：cgo 打开模型、整段/流式（多块 + 词时间戳）、取消、克隆（参考录音 `../output/clone_ref.wav`）、WAV 编解码
- `internal/server`：健康检查、未登录 401、dev-login/退出、未配置 provider 返回 503、`GET /voices`（22 内置 / 9 语言）、WS 流式帧时序、`Cancel` 生效且引擎可继续服务、`TEXT_TOO_LONG`/不支持的语种错误帧、克隆流程（409 重名、按用户隔离、用克隆音色合成）
- 前端浏览器实测：dev 登录 → 工作台生成（首块延迟 ~78ms、词时间轴高亮、会话记录）→ 音色克隆页上传创建 `myclone` → “去工作台使用”预选成功

## 设计取舍

- **go-zero + protobuf**：go-zero 原生 HTTP IDL 是 `.api`，protobuf 原生用于 `zrpc`/`gateway`。这里只有一个业务服务且需同端口提供 WebSocket，因此采用「go-zero rest 服务 + protobuf 作为唯一协议定义」：REST 用 protojson、WS 用 protobuf 二进制；不维护 `.api` 双份类型，也不引入 zrpc/gateway 双层。
- **登录选型**：对比了自建 OAuth2 薄层与 Casdoor / Logto / Zitadel / Keycloak / authentik / Ory / SuperTokens / Better Auth / Supabase Auth。本项目仅需 Google/GitHub 登录且明确“只有登录入库、其余不建库”，故选择 `golang.org/x/oauth2` + `golang-jwt` + SQLite，零额外服务；`internal/auth` 已按提供方接口隔离，未来可平滑换成 OIDC IdP。
- **并发**：libneutts 模型句柄非并发安全，服务用全局互斥 + FIFO 队列（1 个执行 + 最多 `QueueSize` 个等待），队满返回 `BUSY`。
- **单次时长**：模型单次上限约 30 秒；服务端限制 600 字符，超出返回 `TEXT_TOO_LONG`；模型自身截断时 `Done.cutShort=true`，前端显示警告。
- **克隆音色隔离**：引擎内克隆音色键为 `u:<userId>:<name>`，文件存 `data/voices/<userId>/<name>.mtv` + `<name>.json`，列表只返回内置 + 当前用户自己的克隆音色。
- **未做（非目标）**：生成历史 / 音色元数据数据库、音色删除与分享、计费配额、多模型、移动端适配、Docker/CI。生成历史仅保存在页面内存（刷新清空）。

## 许可与第三方

- 本仓库代码：[LICENSE](LICENSE)（Apache-2.0）
- `runtime/` 子模块：[neuphonic/neutts](https://github.com/neuphonic/neutts)，`runtime/` 为 C++ 运行时；第三方声明见 `runtime/THIRD_PARTY_NOTICES.md`
- NeuTTS Mini 1 模型：NeuTTS Open License 1.1（模型目录单独管理，不随仓库分发）
- 内置音色：来自 FLEURS（CC BY 4.0）与 Mozilla Common Voice（CC0 1.0），说明见 [`assets/voices/VOICES.md`](assets/voices/VOICES.md)
- 文本前端数据（`assets/neutts-data/`）：来自 `neutts` 包，声明见 `assets/neutts-data/THIRD_PARTY_NOTICES.md`
