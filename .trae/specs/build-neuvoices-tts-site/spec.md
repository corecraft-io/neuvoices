# Neuvoices：基于 NeuTTS Mini 1 的语音生成体验站 Spec

## Why
`neuvoices` 仓库（`github.com/corecraft-io/neuvoices`，Apache-2.0）目前只有 LICENSE。目标是搭建一个本地可运行、开箱即用的语音生成体验站：把 NeuTTS Mini 1（约 80MB、CPU 可跑、9 语言、流式输出、词级时间戳、音色克隆）的能力，通过 **Vue 前端 + Go（go-zero）后端 + Go CLI** 交付，同时保证实现最小、可演进，避免过度设计。

## What Changes
- 新增 Go 单仓库工程：go-zero REST/WS 服务 + cgo 推理封装 + Go CLI（同一 module 复用同一套 `internal/tts` 推理层）。
- 新增 protobuf 协议定义（`proto/neuvoices/v1/*.proto`）作为唯一接口契约，生成 Go 与 TypeScript 类型；REST 使用 protojson，WebSocket 使用 protobuf 二进制帧。
- 新增 Vue 3 前端：登录页、生成工作台（流式播放 + 词级高亮）、音色克隆页。
- 新增 Google / GitHub OAuth2 登录：自建薄层 OAuth2 + HttpOnly JWT Cookie；仅 `users` / `oauth_identities` 两张表落 SQLite。
- 新增 CLI 工具 `neuvoices`：离线直接生成 TTS（单条 / 批量 / 流式 / 音色克隆）。
- **BREAKING**：无（空仓库从零搭建）。
- 明确非目标：生成历史与音色元数据不落数据库（仅会话内存 / 本地文件）；不引入外部 IdP 服务；不做计费、配额、多模型、移动端。

## Impact
- 新增能力：推理引擎封装（cgo）、TTS CLI、OAuth 登录、流式合成网关、音色克隆管理、Vue 体验站。
- 受影响代码（全部新增）：`proto/`、`cmd/neuvoicesd`、`cmd/neuvoices`、`internal/{tts,auth,voice,service,handler,middleware,config}`、`web/`、`scripts/`、`Makefile`、`etc/neuvoices.yaml`。
- 本地复用资产：
  - 模型目录：`../neutts-mini-1`（已下载并校验的 GGUF + mlmodelc）
  - 已保存克隆音色示例：`../output/my_voice.mtv`
  - 内置 22 个音色：从本机已安装的 `neutts` Python 包复制 `voices/*.mtv` + `voices.json` 到 `assets/voices/`
- 外部依赖：`github.com/neuphonic/neutts` 的 `runtime/` 源码（以 pinned commit 的 submodule 或脚本拉取方式引入），用于 CMake 构建 `libneutts`。

---

## 已确认的需求决策

| 决策点 | 结论 |
| --- | --- |
| Go 接入推理 | **cgo 直接调用 libneutts**（不引入 Python 常驻进程） |
| 登录持久化 | **SQLite**（仅账号相关最小表） |
| MVP 范围 | 生成工作台**包含音色克隆** |
| 流式传输 | **WebSocket**（双向：流式音频 + 词级时间戳 + 中途取消） |

---

## 总体架构

```
┌─────────────────────────────┐        ┌──────────────────────────────────────────┐
│  Vue 3 + TS + Vite (web/)   │        │   neuvoicesd（Go，go-zero rest，单端口）   │
│  /login /auth/callback      │  HTTP  │                                          │
│  /studio  /voices           │◄──────►│  handler ── service ──┬── internal/tts     │
│  Pinia + Naive UI           │  REST  │        │               │   (cgo)          │
│  WebAudio 流式播放           │◄──────►│        │               ▼                  │
└─────────────────────────────┘   WS   │  middleware(auth)   libneutts.{dylib,so} │
                                       │        │               ▲                  │
                                       │        ▼               │                  │
                                       │  SQLite(users)    models/*.gguf          │
                                       │  data/voices/*    assets/voices/*.mtv    │
                                       └──────────────────────────────────────────┘
                                                 ▲ 共用 internal/tts + proto
                                       ┌─────────┴──────────┐
                                       │  CLI: neuvoices    │
                                       │  synth / voices /  │
                                       │  clone（离线直出）  │
                                       └────────────────────┘
```

目录结构：

```
neuvoices/
├── proto/neuvoices/v1/{common.proto,auth.proto,voice.proto,synthesis.proto}
├── cmd/
│   ├── neuvoicesd/main.go          # 服务入口（go-zero rest：REST + WS）
│   └── neuvoices/main.go           # CLI 入口
├── internal/
│   ├── tts/                        # cgo 封装 libneutts（唯一推理实现）
│   ├── config/                     # 配置加载
│   ├── auth/                       # OAuth2 提供方、JWT、SQLite store
│   ├── voice/                      # 内置音色 + 克隆音色（文件存储）
│   ├── service/                    # auth / voice / synthesis 业务逻辑
│   ├── handler/                    # go-zero HTTP handler + WS handler
│   └── middleware/                 # Cookie JWT 鉴权、CORS（开发用）
├── gen/go / gen/ts                 # protoc / ts-proto 生成物（提交入库）
├── runtime/                        # neuphonic/neutts runtime 源码（submodule，固定 commit）
├── assets/voices/                  # 22 个内置 .mtv + voices.json（含 VOICES.md 许可说明）
├── data/                           # 运行时生成（gitignore）：neuvoices.db、voices/<userId>/<name>.mtv+json
├── etc/neuvoices.yaml              # 配置
├── scripts/{build_lib.sh,gen_proto.sh}
├── web/                            # Vue 3 + TS + Vite
├── Makefile
└── .env.example
```

---

## 一、推理接入：cgo 直接调用 libneutts

### 依据
`neutts` 运行时是 C/C++ 实现、单一头文件 `runtime/include/neutts.h`，支持流式回调、词时间戳与音色克隆（本机 Python 包内 `libneutts.dylib` 即由该源码构建；`_runtime.py` 中的 ctypes 声明已验证 API 形态）：

| 用途 | C API |
| --- | --- |
| 打开模型（backbone + decoder） | `neutts_model_open(backbone, decoder, options*, &model)` / `neutts_model_close` |
| 选项 | `neutts_options_default()` → `Options{n_threads, data_dir, neural_engine, telemetry, reserved}` |
| 打开音色 | `neutts_voice_open_ex(model, mtv_path, transcript, language, &voice, &warnings)` / `neutts_voice_close` |
| 整段合成 + 词时间戳 | `neutts_synthesize(model, voice, text, language, seed, &audio)`、`neutts_audio_word_count`、`neutts_audio_word` |
| 流式合成 + 词回调 | `neutts_synthesize_stream_words(model, voice, text, language, seed, audio_cb, word_cb, userdata, &audio)` |
| 克隆音色 | `neutts_voice_create_ex(model, encoder_path, samples, n, rate, transcript, language, save_as?, &warnings)` |
| 释放/错误 | `neutts_audio_free`、`neutts_last_error()` |

### 设计
- 构建：`scripts/build_lib.sh`
  `git clone --recurse-submodules`（或 submodule，固定已验证 commit）→ `cmake -S runtime -B runtime/build -DCMAKE_BUILD_TYPE=Release -DNEUTTS_SHARED=ON` → `libneutts.dylib`（macOS）/ `libneutts.so`（Linux）+ `neutts.h`。
- `internal/tts`（cgo）：
  - `type Engine`：进程内单例，持有 `model` 指针、已加载音色缓存（`map[name]*Voice`）、`sync.Mutex`（推理调用串行化；模型句柄非并发安全，与官方 Python 包装行为一致）。
  - `Open(Config{ModelDir, VoicesDir, Threads, NeuralEngine, Telemetry:false})`。
  - `Synthesize(ctx, text, voice, lang, seed) (Audio, Words, error)`：整段。
  - `SynthesizeStream(ctx, text, voice, lang, seed, onWords func([]Word), onAudio func(pcm []float32) error) (Result, error)`：通过 `//export` 回调把 C 浮点块立即拷贝为 Go slice；`onAudio` 返回错误或 ctx 取消 → 回调返回非 0 中止生成；`Result` 含 `DurationSeconds`、`CutShort`（来自 `neutts_audio_cut_short`）。
  - `CloneVoice(ctx, name, transcript, lang, wav []byte, encoderPath) (Warnings, error)`：WAV 解析（`github.com/go-audio/wav` 或自实现 PCM16/Float32 解析 + 混为单声道）→ `neutts_voice_create_ex` → `.mtv`。
  - cgo 约束：回调内不得持有 Go 指针传入 C；不跨回调保存 C 内存；`runtime.KeepAlive`；错误码映射（1 非法参数、2 文件不存在、5 不支持语言、6 内存错误 → Go error + 可读文案）。
- 数据约定：音频 24kHz mono float32（PCM 流）；落盘 WAV 用 16-bit PCM。
- 平台：macOS（arm64，可选 Neural Engine）与 Linux（x86-64/arm64，CPU）。`NeuralEngine: background|wait|off` 映射 `options.neural_engine`；`telemetry=0` 默认关闭。
- 内置音色：`assets/voices/*.mtv` + `voices.json`（name → language, transcript）；许可：模型 NeuTTS Open License 1.1、voice encoder Apache-2.0、音色数据 FLEURS CC BY 4.0 / Common Voice CC0，随仓库保留 `VOICES.md` 与第三方声明。
- 并发与容量（MVP）：全局串行队列（FIFO，最多排队 4，超出返回 `BUSY`）；流式任务在回调写入 WS 时自然背压。

---

## 二、Go 后端（go-zero + protobuf）

### 2.1 技术选型说明
- go-zero 原生的 HTTP IDL 是 `.api`，protobuf 原生用于 `zrpc` / `gateway`（`google.api.http`）。本项目的约束是"go-zero 框架 + protobuf 作为协议定义"，且只有一个业务服务、需要同端口提供 WebSocket。若引入 `zrpc + gateway`，WS 仍需另起 HTTP 入口，且需处理直连 target、双 IDL 与额外进程，属于过度设计。
- **采用方案**：单个 go-zero `rest` 服务作为唯一 HTTP/WS 入口；**所有接口消息与 WS 事件由 protobuf（`proto/neuvoices/v1`）定义**，`protoc-gen-go` / `ts-proto` 生成 Go、TS 类型；REST 请求/响应体用 `protojson`；WS 帧为 protobuf 二进制。路由以 `rest.WithRoutes` / `AddRoutes` 注册（go-zero 的 `Route` 即 `http.HandlerFunc`，WS 升级同理）。
- go-zero 仍提供：Server 与优雅退出、日志、超时、CORS/鉴权中间件、panic 恢复、Prometheus 指标钩子。
- 记录为设计决策：不生成 `.api` 文件，避免双 IDL 漂移；若未来拆微服务，proto 可直接迁到 `zrpc + gateway`。

### 2.2 协议定义（proto 摘要）

```proto
// proto/neuvoices/v1/common.proto
syntax = "proto3";
package neuvoices.v1;
option go_package = "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1;neuvoicesv1";

message User { string id=1; string email=2; string name=3; string avatar_url=4; }

message Voice {
  string name=1; string language=2; string kind=3; // builtin | cloned
  string transcript=4; string owner_id=5; string created_at=6;
}
message Word { string text=1; double start=2; double end=3; }
```

```proto
// auth.proto
service AuthService {
  rpc LoginUrl(LoginUrlRequest) returns (LoginUrlResponse);      // GET  /api/v1/auth/{provider}/login
  rpc Callback(CallbackRequest) returns (CallbackResponse);      // GET  /api/v1/auth/{provider}/callback
  rpc Me(MeRequest) returns (User);                              // GET  /api/v1/auth/me
  rpc Logout(LogoutRequest) returns (LogoutResponse);            // POST /api/v1/auth/logout
  rpc DevLogin(DevLoginRequest) returns (User);                  // POST /api/v1/auth/dev-login（仅 dev）
}
```

```proto
// voice.proto
service VoiceService {
  rpc ListVoices(ListVoicesRequest) returns (ListVoicesResponse); // GET  /api/v1/voices
  rpc CloneVoice(CloneVoiceRequest) returns (Voice);              // POST /api/v1/voices/clone
}
message CloneVoiceRequest {
  string name=1; string language=2; string transcript=3;
  bytes audio_wav=4; // 原始 wav 字节，JSON 中 base64；≤5MB，建议 5~8 秒单人
}
message ListVoicesResponse { repeated Voice voices=1; repeated string languages=2; }
```

```proto
// synthesis.proto —— WebSocket /api/v1/ws/synthesize 帧（二进制 protobuf）
message WsClientMessage { oneof payload { StartSynthesis start=1; Cancel cancel=2; } }
message StartSynthesis { string text=1; string voice=2; string language=3; optional uint64 seed=4; }
message Cancel {}

message WsServerMessage {
  oneof payload {
    SessionStarted started=1;
    WordTimings words=2;
    AudioChunk audio=3;
    Done done=4;
    Error error=5;
  }
}
message SessionStarted { string session_id=1; uint32 sample_rate=2; } // 24000
message WordTimings { repeated Word words=1; }      // 自上个音频块以来新增的词及绝对时间（秒）
message AudioChunk { bytes pcm_f32le=1; }           // 24kHz 单声道 float32 LE，连续音频
message Done { double duration_seconds=1; bool cut_short=2; }
message Error { string code=1; string message=2; } // UNAUTHENTICATED|BUSY|INVALID_ARGUMENT|TEXT_TOO_LONG|ENGINE_ERROR
```

### 2.3 REST 接口清单

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/v1/health` | 否 | 健康检查（返回引擎状态） |
| GET | `/api/v1/auth/{provider}/login?redirect=` | 否 | provider ∈ google\|github；302 到第三方授权页 |
| GET | `/api/v1/auth/{provider}/callback` | 否 | 校验 state → 换 token → upsert 用户 → 写 Cookie → 302 前端 |
| GET | `/api/v1/auth/me` | 是 | 当前用户 |
| POST | `/api/v1/auth/logout` | 是 | 清除会话 Cookie |
| POST | `/api/v1/auth/dev-login` | 否（仅 `Auth.DevLogin=true` 且本机） | 本地开发一键登录 |
| GET | `/api/v1/voices` | 是 | 内置音色 + 当前用户克隆音色 + 支持语言列表 |
| POST | `/api/v1/voices/clone` | 是 | 克隆音色（JSON，audio_wav 为 base64） |
| GET | `/api/v1/ws/synthesize` | 是（Cookie） | WebSocket 升级，流式合成 |

响应约定：成功 body 为 protojson（字段名 `camelCase` 或 `snake_case` 统一为 protojson 默认 `lowerCamelCase`）；错误 body 为 `{"code":"...","message":"..."}`，HTTP 状态码语义化（400/401/409/413/503）。

### 2.4 登录组件调研对比与选型（需求 3）

调研范围：自建 OAuth2 薄层 + 主流可自托管开源身份组件（2026-12 现状）。或为完整 IdP 服务、或为库：

| 方案 | 形态 / 技术栈 | License | 额外依赖 | 现成 Google/GitHub 登录 | Vue + Go 接入成本 | 结论 |
| --- | --- | --- | --- | --- | --- | --- |
| **自建薄层 OAuth2**（`golang.org/x/oauth2` + `golang-jwt/jwt/v5` + SQLite） | 库，嵌入当前 Go 服务 | BSD-3 / MIT | 无（复用 SQLite） | 自己写 2 个 provider（各 ~60 行） | 低：Vue 仅两个按钮 + 回调页 | **选用**：零额外服务、最小依赖，符合"仅登录入库、不过度设计" |
| Casdoor | 完整 IdP，Go + React，自带管理台 | Apache-2.0 | 独立服务 + 自身 DB（可用 SQLite 体验） | 控制台配置 OAuth 应用即可 | 中：`casdoor-go-sdk` + 跳转其登录页 | 备选：若未来要多登录方式/管理后台/企业 SSO 可平滑替换；当前偏重 |
| Logto | 完整 IdP，TypeScript + PostgreSQL | MPL-2.0 | 独立服务 + **PostgreSQL** | 内置 | 中：Go SDK + Vue SDK，引入 Node 运行时 | 否：额外数据库与运行时，超范围 |
| Zitadel | 完整 IdP，Go + PostgreSQL | AGPL-3.0（API/SDK Apache-2.0） | 独立服务 + PostgreSQL | 内置 | 中高：面向多租户 B2B，概念多 | 否：过重且 AGPL |
| Keycloak | 完整 IdP，Java + 外部 DB | Apache-2.0 | JVM + Postgres/MySQL | 内置（Identity Brokering） | 高：主题定制、体量重 | 否：与"轻体验站"不匹配 |
| authentik | 完整 IdP，Python + PostgreSQL | MIT（core，企业功能专有） | 独立服务 + PostgreSQL | 内置 | 中高 | 否：额外 Python 服务与 DB |
| Ory Kratos / Hydra | 身份/授权组件，Go | Apache-2.0 | PostgreSQL + 多组件编排 | 需配置 identity schema、broker | 高 | 否：组件化过重 |
| SuperTokens | 认证库 + 自托管 core | Apache-2.0（core） | core 需 DB，或云服务 | 有第三方登录配方 | 中 | 否：引入额外 core 服务，收益不及自建 |
| Better Auth | TypeScript 认证库 | MIT | 需 Node 后端 | 内置 | 不适用：Go 后端无法直接复用 | 否 |
| Supabase Auth（GoTrue） | Go 认证服务 | Apache/MIT | 需 PostgreSQL + GoTrue 服务 | 内置 | 中 | 否：为 Auth 引入 supabase 生态 |

**选型结论：自建薄层 OAuth2 + HttpOnly JWT Cookie + SQLite**
- 仅需 Google / GitHub 两个 provider：`golang.org/x/oauth2` 直接对接；`state` 防 CSRF，Google 附加 PKCE（S256）。
- 会话用 HttpOnly + SameSite=Lax Cookie 里的 JWT（HS256，7 天），不需要 sessions 表；退出即清 Cookie（MVP 不维护吊销列表）。
- 登录模块封装为 `internal/auth`（`Provider` 接口 + 存储接口），未来若切 Casdoor/Logto，只需替换该模块实现，接口与前端流程不变。
- 前端不引入第三方登录组件：Vue 登录页自绘两个品牌按钮（Google/GitHub 规范要求使用官方品牌色与图标，SVG 内联即可）。

### 2.5 登录流程

1. 用户点击"使用 GitHub 登录" → 浏览器跳 `GET /api/v1/auth/github/login?redirect=/studio`
2. 服务端生成随机 `state`（32B）+（Google 额外）PKCE `code_verifier`，存入短期 HttpOnly Cookie `nv_oauth_state`（5 分钟、Path=/api/v1/auth），302 到 provider 授权页（Google scope `openid email profile`；GitHub scope `read:user user:email`）
3. Provider 回调 `GET /api/v1/auth/{provider}/callback?code&state`：校验 state Cookie 一致 → 服务端换 access_token → 取用户信息（Google userinfo；GitHub `/user` + `/user/emails` 取 primary & verified 邮箱，无则用 noreply 邮箱）→ 事务内 upsert：按 `(provider, provider_user_id)` 查 `oauth_identities`，否则按 email 关联或新建 `users` + 插入身份 → 签发 JWT 写入 `nv_session` Cookie（HttpOnly、SameSite=Lax、Path=/、Max-Age 7d、`Secure` 由配置决定，本地 http 关闭）→ 302 到 `FrontendURL + redirect`
4. 前端 `/auth/callback` 页面调用 `GET /api/v1/auth/me` 获取用户信息并写入 Pinia，跳转 `/studio`
5. 退出：`POST /api/v1/auth/logout` 清 Cookie
6. 降级：未配置某 provider 凭据时，其 login 接口返回 `503 PROVIDER_NOT_CONFIGURED`，前端按钮禁用并提示；本地开发可开启 `Auth.DevLogin`（默认关闭，仅绑定 127.0.0.1 时生效）一键生成测试用户

### 2.6 SQLite 最小表结构（仅账号）

```sql
CREATE TABLE IF NOT EXISTS users (
  id          TEXT PRIMARY KEY,           -- UUID v4
  email       TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL DEFAULT '',
  avatar_url  TEXT NOT NULL DEFAULT '',
  created_at  DATETIME NOT NULL,
  updated_at  DATETIME NOT NULL
);
CREATE TABLE IF NOT EXISTS oauth_identities (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id           TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider          TEXT NOT NULL,        -- google | github
  provider_user_id  TEXT NOT NULL,
  created_at        DATETIME NOT NULL,
  UNIQUE(provider, provider_user_id)
);
```

- 驱动：`modernc.org/sqlite`（纯 Go，避免再引入 cgo 依赖），`database/sql` + 轻量 repo 层；启动时执行内嵌 SQL 自动建表（WAL 模式）。不使用 `goctl model`（其面向 MySQL/Postgres）。
- **不建表**：生成历史、音色记录、任务、计费。生成历史仅保留在前端会话内存；克隆音色用文件系统存储（`data/voices/<userId>/<name>.mtv` + 同名 `.json` sidecar 存 `{name, language, transcript, owner_id, created_at, kind:"cloned"}`）。

### 2.7 WebSocket 流式合成协议与行为

- 升级：`GET /api/v1/ws/synthesize`，升级前校验 `nv_session` Cookie；未认证返回 401（或升级后立即发 `Error{UNAUTHENTICATED}` + close 4401）。
- 客户端 → 服务端：二进制帧 `WsClientMessage`；每条连接一次只处理一个活跃合成（发新 `StartSynthesis` 前须等 `Done`/`Error`，否则 `Error{INVALID_ARGUMENT}`）。
- 服务端 → 客户端：二进制帧 `WsServerMessage`，时序：
  1. `SessionStarted{session_id, sample_rate:24000}`
  2. 循环：若该块有新增词则先发 `WordTimings`，再发 `AudioChunk`（float32 LE 原始采样，块大小由运行时决定）
  3. 结束：`Done{duration_seconds, cut_short}`
  4. 异常：`Error{code, message}`，非致命后不关闭连接，便于重试
- 取消：客户端发 `Cancel` 或断开连接 → 取消 ctx → C 音频回调返回非 0 停止推理 → 释放音频资源；不计错误。
- 队列：引擎忙时进入 FIFO 队列（上限 4）；队满立即 `Error{BUSY}`；排队中仍可 `Cancel`。
- 文本限制：`len(text) > TTS.MaxTextChars`（默认 600 字符，约 30 秒）直接 `Error{TEXT_TOO_LONG}`；模型自身 30s 截断时 `Done.cut_short=true`。
- 背压：每连接发送队列容量有限（如 32 帧），写满即阻塞推理回调，避免内存膨胀。

### 2.8 配置（`etc/neuvoices.yaml`）

```yaml
Name: neuvoices
Host: 127.0.0.1
Port: 8888
Log:
  Level: info
Auth:
  JwtSecret: ${NEUVOICES_JWT_SECRET}      # 必填，本地示例可用 dev secret
  CookieName: nv_session
  SessionTTLHours: 168
  FrontendURL: http://localhost:5173
  CallbackBaseURL: http://localhost:8888
  DevLogin: false                          # 仅本地开发可开
  Providers:
    google:
      ClientID: ${GOOGLE_CLIENT_ID}
      ClientSecret: ${GOOGLE_CLIENT_SECRET}
    github:
      ClientID: ${GITHUB_CLIENT_ID}
      ClientSecret: ${GITHUB_CLIENT_SECRET}
TTS:
  ModelDir: ../neutts-mini-1
  VoicesDir: ./assets/voices
  DataDir: ./data
  Threads: 0
  NeuralEngine: background
  MaxTextChars: 600
  QueueSize: 4
```

`.env.example` 列出所有环境变量；`etc/neuvoices.yaml` 支持 `${VAR}` 展开或由启动脚本 `envsubst`。

---

## 三、CLI 工具（Go，`cmd/neuvoices`）

- 与后端同一 module、同一 `internal/tts` 推理层；**不依赖**后端进程与网络；二进制构建：`make cli` → `bin/neuvoices`（需先 `make lib` 构建 libneutts；cgo 需要 C 编译器）。
- 全局参数：`--model-dir`（默认 `./models`，回退 `NEUVOICES_MODEL_DIR`、`../neutts-mini-1`）、`--voices-dir`（默认 `./assets/voices`）、`--data-dir`（默认 `./data`）、`--threads`、`--neural-engine background|wait|off`、`--seed`。
- 子命令：

| 子命令 | 关键参数 | 行为 |
| --- | --- | --- |
| `synth` | `--text`（可重复）或 `--input FILE`（`.txt` 每行一句 / `.jsonl` 每行 `{text, voice, language, output, seed}` / `-` 标准输入）；`--voice`、`--language`（默认 en）、`--out-dir`（默认 `./output`）、`--output`（仅单条）、`--stream` | 生成 WAV；默认命名 `<out-dir>/<idx:04d>_<lang>_<voice>.wav`；`--stream` 时边生成边写 WAV 并逐块打印到达时间、首块延迟、块数；批量单条失败不中断，最终以非零退出码返回 |
| `voices` | `--json`（可选） | 列出内置音色（名称/语言/文字稿）与 `data/voices` 下的克隆音色 |
| `clone` | `--name`、`--audio <wav|mtv>`、`--transcript`、`--language`、`--save-as`、`--say`（可重复） | 从 wav 克隆音色并保存 `.mtv` + sidecar（需要 encoder 文件）；`--audio` 为 `.mtv` 时直接加载音色（无需 encoder）；`--say` 用新音色合成试听 wav |
| `version` / `--help` | — | 版本与帮助 |

- 退出码：`0` 全部成功；`1` 有任务失败；`2` 参数/配置/模型错误。
- 与既有 `../neutts_cli.py` 行为对齐（批量命名、jsonl、流式打印），便于对照验证。

---

## 四、前端（Vue 3 + TS + Vite）

### 4.1 技术栈
- Vue 3 + TypeScript + Vite + Vue Router + Pinia。
- UI 组件库：**Naive UI**（TS 类型完整、按需引入、暗色主题与自定义主题变量方便做"声音工作台"视觉；对比：Element Plus 更偏中后台、Ant Design Vue 体量更大、Reka UI/shadcn-vue 需自建大量样式与 Tailwind 工程，对 4 个页面偏重）。
- 协议类型：`ts-proto` 从 `proto/` 生成 TS 消息类型（REST 用 protojson 解码，WS 用 `fromBinary`/`toBinary`）。
- API 封装：`web/src/api/client.ts`（`fetch` + `credentials: "include"` + 统一错误解析）；开发环境 Vite proxy：`/api` 与 `/api/v1/ws`（ws:true）→ `http://127.0.0.1:8888`。
- 流式音频播放：Web Audio API（`AudioContext` 采样率 24000 或系统采样率重采样由浏览器处理）+ **AudioWorkletNode** 环形缓冲队列（首块到达即播放、低延迟、取消即刻静音）；下载 WAV 由前端把内存 float32 PCM 编码为 16-bit mono WAV Blob。
- 音频输入（克隆页）：`<input type=file>` 选取 wav（必做）；浏览器麦克风录音（MediaRecorder → `decodeAudioData` → 前端重采样/编码 wav）为可选增强。

### 4.2 页面与路由

| 路由 | 页面 | 鉴权 | 内容 |
| --- | --- | --- | --- |
| `/login` | 登录页 | 否 | 品牌区（NeuTTS Mini 1 特性一句话）+ Google/GitHub 登录按钮 + 最近使用说明；已登录则跳 `/studio` |
| `/auth/callback` | 回调落地页 | 否 | 读取 query，调用 `me`，成功跳 `redirect`（默认 `/studio`），失败回 `/login` 并提示 |
| `/studio` | 生成工作台 | 是 | 核心：文本输入、语言/音色/seed、流式播放、词级高亮、会话历史 |
| `/voices` | 音色克隆 | 是 | 上传参考录音 + 文字稿创建音色、我的音色列表、试听 |

- 路由守卫：应用启动调 `GET /api/v1/auth/me`（缓存于 auth store）；受保护路由 401 → `/login?redirect=<fullPath>`。
- 全局顶栏（登录后）：品牌 Logo、导航（工作台 / 音色克隆）、用户头像 + 名称 + 下拉（退出登录）。
- 布局：桌面优先（≥1024px 工作台两栏；窄屏单栏堆叠），不做移动端深度适配。

### 4.3 状态管理
- `stores/auth.ts`：`user`、`loaded`、`fetchMe()`、`login(provider, redirect)`（整页跳转）、`logout()`。
- `stores/voices.ts`：`voices`（内置 + 我的克隆）、`languages`、`fetchVoices()`。
- `stores/studio.ts`：当前会话状态机、输入文本/选项、已生成 PCM、词列表、本次会话历史（内存，最多 20 条）。

---

## 五、生成 TTS 交互方案设计（需求 4）

### 5.1 状态机

```
idle ──点击生成──► connecting ──WS 建立+Sent Start──► queued（可选，服务端 BUSY 队列中）
                       │                                  │ SessionStarted
                       ▼                                  ▼
                     error ◄──Error 帧/异常关闭──  waiting_first_audio ──首块 AudioChunk──► streaming
                                                                                  │ Done 且播放完
任意生成态 ──点击取消/断连──► cancelled                                            ▼
                                                                                 done ──重播──► playing
```

### 5.2 工作台布局与交互

**A. 输入与配置区（左栏/上区）**
1. 文本输入框（自动增高，右侧显示 `已输入 N / 600` 字符计数；超过上限时按钮禁用并标红提示"过长，请分段（单次约 30 秒）"）。提供 3 个示例文本快捷填充（中/英/日各一）。
2. 语言选择：下拉（9 种语言 + 英文覆盖提示 `en` / `de` / `fr` / `es` / `pt` / `it` / `ko` / `zh` / `ja`）。切换语言时音色列表自动重排：该语言音色置顶默认选中，其他语言音色折叠在"其他语言音色（效果可能下降）"分组。
3. 音色选择：网格/下拉卡片，每项显示 名称 + 语言标签 + 类型标签（内置/克隆）；选中态高亮；记住上次选择（localStorage，失效则回退该语言首个内置音色）。
4. 高级选项（折叠，默认收起）：`seed`（数字输入，留空随机）。
5. 主按钮"生成语音"（`Cmd/Ctrl+Enter` 触发）；生成中变为"取消生成"（危险色）。

**B. 生成与播放过程（右栏/下区）**
6. 点击生成：若无文本 toast 提示；禁用配置项与输入（只读保留）；状态条显示阶段：
   - `connecting`："连接中…"
   - `queued`："排队中，前面还有 N 个任务"
   - `waiting_first_audio`："等待首块音频…（已等待 X ms）"
   - `streaming`："正在播放 · 首块延迟 XX ms"
7. 首块到达即开始播放，不等整句；同时附加词时间戳：
   - "词带"：每个 `WordTimings` 追加词元（显示 `word.text`，英文原词、数字已展开、中文拼音、日文假名），按**播放时钟**（当前已播放秒数 ∈ [start, end)）高亮当前词并自动滚动到居中；点击词带不跳转（MVP 不提供拖动时间轴）。
   - 原文展示区保持原文只读；当词元与原文不一致（如中文拼音）时，词带即"跟读轨"，并附 tooltip 说明"显示的是模型实际读音"。
   - 进度：双层进度条 —— 外层"已生成/总生成"随帧推进，内层"已播放"；显示 `已播放 1.2s / 已生成 4.8s`。
8. 取消：点击"取消生成"→ 停止 AudioWorklet 输出并清空队列 → 发送 `Cancel` 帧 → 关闭 WS → 状态 `cancelled`。已生成部分保留可回放（标注"已取消，仅含前 N 秒"）。
9. 结束：收到 `Done` 且播放到末尾 → 状态 `done`；摘要条显示"总时长 X.XXs · 首块 XXms · 总耗时 XXms · 音色 · 语言"；若 `cut_short=true` 显示警告条"文本超过 30 秒上限，音频已截断，建议分成多段生成"。
10. 完成后操作：**重播**（用内存 PCM 再次播放，不重发请求）、**下载 WAV**、**重新生成**（可改文本/参数）、**复制原文**。
11. 本次会话记录（内存，最多 20 条）：每条 {文本摘要, 音色, 语言, 时长, 创建时间, PCM, 词列表}，支持重播/下载；刷新页面即清空（界面注明"记录仅在本次会话保留"）；不做数据库。

**C. 异常与恢复**
- WS 握手 401 / close 4401：toast "登录已过期，请重新登录" → 跳 `/login?redirect=/studio`。
- `Error{TEXT_TOO_LONG}`：输入区标红提示 + 保留输入。
- `Error{BUSY}`：toast "当前生成繁忙，请稍后重试" + 保留输入与参数，可重试。
- `Error{INVALID_ARGUMENT}` / `ENGINE_ERROR`：toast 显示 message；状态回退到可重试。
- 网络断开/非正常关闭（未收到 Done）：状态 `error`，提示"连接中断，已生成部分可回放"，提供"重试"。
- 引擎未就绪（health 返回未加载）：页面顶部常驻错误条 + 重试按钮。

**D. 键盘与细节**
- `Cmd/Ctrl+Enter` 生成/取消切换；Esc 取消（生成中）。
- 状态变化通过 `aria-live="polite"` 播报；按钮 loading/disabled 完整；所有错误用统一 toast + 内联提示双层。
- 可选：播放音量（默认 100%，MVP 仅静音开关）。

### 5.3 音色克隆交互（`/voices`）

1. 表单区：
   - 音色名称（2~20 字符；不能与内置或已有克隆重名）
   - 语言（9 种，默认 en/zh 由参考录音决定）
   - 参考录音：拖拽/点击上传 `wav`（≤5MB）；前端解析头部校验：采样率 16~44kHz、单声道/双声道（双声道提示后端会混音）；时长 <3s 红色拒绝，3~5s 黄色建议，5~8s 绿色最佳，>20s 红色拒绝；显示迷你波形条（可选）。可选"使用麦克风录制"按钮（录完自动转 wav 填入）。
   - 文字稿：必填，与录音逐字一致（placeholder 示例 + 提醒；支持多行）。
   - 提交按钮"创建音色"（loading 态）；成功后清空表单。
2. 结果反馈：
   - 成功：新音色卡片插入"我的音色"列表（名称、语言、"克隆"标签、创建时间），toast 成功；若服务端返回 `warnings`（lib 警告位掩码：首尾静音/录音过短/噪声/回声等）则用 warning 条逐条展示对应中文建议（如"录音首尾可能有静音，建议裁剪"）。
   - 失败：400 参数错误内联高亮；413 文件过大；503 encoder 缺失（提示检查模型目录）。
3. 我的音色列表卡片操作：
   - "去工作台使用" → `/studio?voice=<name>&lang=<lang>`（工作台读取 query 预选）
   - "试听"：展开小输入框 + 生成按钮，复用与工作台相同的流式 WS 播放组件（复用 `useStreamSynth` composable）
4. 内置音色区块：只读展示 22 个内置音色（名称、语言）及说明"内置音色来自开源数据集，不可删除"。
5. 隔离：列表仅返回内置 + 当前登录用户自己的克隆音色；服务端按 userId 目录存储与鉴权。

---

## 六、非目标（明确不做）

- 生成历史、任务、音色元数据、会话的数据库建模（仅登录两表；其余为内存 / 文件）。
- 音色删除、重命名、分享、社区广场。
- 计费、配额、限流系统、多用户并发调度（仅串行队列 + 上限保护）。
- 多模型切换（NeuTTS Air / 2E）、模型下载管理 UI。
- 生产 TLS/反向代理/域名部署、CI/CD 流水线、Docker 化（提供 Makefile 本地运行即可；不排除后续补充）。
- 移动端专门适配。

---

## 七、风险与备选

| 风险 | 缓解 |
| --- | --- |
| libneutts 源码构建条件（CMake ≥3.20、C++20、submodule 拉取） | `scripts/build_lib.sh` 封装；文档写明 macOS/Linux 依赖；本机已有可用 `libneutts.dylib` 可直接先行验证 cgo 链接 |
| C API 回调与 cgo 边界（回调入 Go、Zombie 指针） | 回调内立即拷贝；`//export` 最简签名；单元测试覆盖流式块数/词数/取消 |
| 单模型并发 | 全局互斥 + FIFO 队列上限 4 + `BUSY` 错误码 |
| 30 秒单次时长上限 / 600 字符保护 | 前端计数 + 服务端校验 + `cut_short` 警告条 |
| 中文/日文词元是拼音/假名，无法直接高亮原文 | 交互采用"词带（读法轨）"而非强行对齐原文；英文可后续迭代对齐 |
| OAuth 凭据缺失导致本地无法体验 | 提供 `Auth.DevLogin`（默认关闭，仅本机绑定生效） |
| protobuf 与 go-zero 路由组合非 goctl 生成路径 | 手写路由 + protojson 轻封装；在 spec 中记录为有意识的设计取舍 |

---

## 八、验证与验收

- Go 单测：`internal/tts`（打开模型、整段/流式块与词、取消、克隆）、`internal/auth`（state 校验、JWT 签发/校验、SQLite upsert）。
- 集成：启动 `neuvoicesd`（`DevLogin=true`）→ `dev-login` 取 Cookie → `GET /voices`、WS `StartSynthesis` 收到 `started/words/audio/done` 且音频可拼接为有效 WAV；`Cancel` 能提前终止；`clone` 上传 wav 后出现在列表。
- CLI smoke：`neuvoices synth --text ... --stream`、`--input jobs.jsonl`、`neuvoices clone ... --say ...`，校验输出 wav 采样率 24000 / 非空 / 时长合理。
- 前端：`npm run build` 通过；手工走查 登录（真实 OAuth 或 dev-login）→ 生成（流式播放、词高亮、取消、重播、下载）→ 克隆音色 → 工作台使用克隆音色。
- 具体条目见 `checklist.md`。
