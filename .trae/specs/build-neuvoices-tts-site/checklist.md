# Checklist

- [x] 仓库骨架、Makefile、构建脚本可一键构建 libneutts / Go 服务 / Go CLI / Vue 前端
- [x] proto/neuvoices/v1 作为唯一接口协议定义，成功生成 Go 与 TypeScript 类型且无重复 IDL（不维护 .api 业务类型定义）
- [x] Go 服务基于 go-zero rest 提供 REST 与 WebSocket，并启用了鉴权中间件与统一错误响应格式
- [x] Go 推理层通过 cgo 直接调用 libneutts（不依赖 Python 子进程），支持整段、流式（音频块 + 词时间戳）、取消、音色克隆
- [x] CLI `neuvoices synth` 可离线直接生成 WAV（单条 / 批量 txt / 批量 jsonl / --stream），输出 24kHz 有效 WAV 且退出码正确（0/1/2）
- [x] CLI `neuvoices clone` 可从 wav 克隆并保存 .mtv+sidecar，且可复用 .mtv 合成；`neuvoices voices` 可列出内置与克隆音色
- [x] Google / GitHub OAuth 登录流程完整（state 校验、回调换 token、取用户信息、Cookie 会话、退出），未配置凭据时返回 503 且前端有明确提示
- [x] 仅 `users` 与 `oauth_identities` 两张表落 SQLite；生成历史、任务、音色元数据未建任何数据库表（历史仅会话内存，克隆音色为本地文件 + sidecar）
- [x] 未认证访问受保护 REST/WS 返回 401，前端受保护路由跳转 `/login?redirect=...`
- [x] WebSocket 合成流按序发出 SessionStarted / WordTimings / AudioChunk / Done，支持 Cancel 先生效并提前停止推理；队列上限与 TEXT_TOO_LONG 校验生效
- [x] 工作台支持：流式边生成边播放（首块即播）、词级高亮（播放时钟驱动）、取消、重播（不重新请求）、下载 WAV、30s 截断警告、会话内记录（≤20 条）
- [x] 工作台异常处理齐全：登录过期、BUSY、网络中断、引擎错误均有可理解提示并可重试
- [x] 音色克隆页支持上传 wav + 文字稿创建音色，校验分级提示生效，警告位掩码文案展示，我的音色仅当前用户可见并可"去工作台使用"/试听
- [x] 内置 22 个音色随仓库提供且许可说明（Model License / encoder Apache-2.0 / FLEURS CC BY 4.0 / Common Voice CC0）齐备
- [x] Go 单测与集成测试（internal/tts、auth、WS 协议）通过：`go vet ./...`、`go test ./...`
- [x] 前端 `npm run build` 通过，`make dev` 可按 README 启动并完成端到端手工验收（登录 → 生成 → 克隆 → 使用克隆音色）
