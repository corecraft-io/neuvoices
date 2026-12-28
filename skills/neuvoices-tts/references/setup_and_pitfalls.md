# neuvoices 本地合成环境与实战坑

## 与 arktts 的对比（面向 AI 工具接入）

| 维度 | arktts-narration | neuvoices-tts |
| --- | --- | --- |
| 引擎 | ONNX Runtime，常驻 `arktts-server`（端口 8024） | libneutts（cgo）内嵌 CLI 与 go-zero 服务；CLI 离线单次进程 |
| 语言/音色 | 仅中文；固定 `speaker_woman` / `speaker_man` | 9 语种（en/fr/de/es/pt/it/ko/zh/ja）；22 个内置音色 + 克隆音色 |
| 输出格式 | 服务端 44100 Hz，脚本重采样到 48000 Hz mono 16bit | 原生 24000 Hz mono 16bit PCM WAV |
| 同步合成 API | `POST /v1/audio/speech`（OpenAI 兼容，无鉴权） | `POST /api/v1/synthesize`（protojson）与 `POST /v1/audio/speech`（OpenAI 兼容 JSON）；均返回 `audio/wav` |
| 健康检查 | `GET /api/health` → `engine_ready` | `GET /api/v1/health` → `engineReady` |
| 鉴权 | 无（仅本机 127.0.0.1:8024） | 登录 Cookie；或 `X-API-Key` / `Authorization: Bearer`（`Auth.APIKey`，身份映射 `local`） |
| 鉴权下的克隆音色 | 不适用 | API Key 可用内置音色 + `<data-dir>/voices/local/` 下 CLI 创建的音色；Web 上传的克隆音色归属登录用户 |
| 拆分修复阈值 | 长段易「整块快读」，按 ≤30 字拆块 | 无整块快读缺陷，但单次服务请求上限 600 字 / 约 30 秒；默认按 ≤60 字拆块（可 `--chunk-max`） |
| 语速判据 | 约 5.2–6.0 字/秒正常；<3.5 SLOW，>8.0 FAST | 沿用同一判据（实测 neuvoices 中文 141 字 → 25.96s → 5.93 字/秒） |
| 拼轨/响度 | ffmpeg concat + loudnorm | 基础拼轨用 Python 标准库 `wave`（无 ffmpeg 依赖）；`--loudnorm` 用 ffmpeg |

## 入口与端点

- CLI：`<repo>/bin/neuvoices`（`make cli` 构建）
  - `synth --text ... --language zh --output out.wav`
  - `synth --input segments.json|tasks.jsonl --out-dir out/ [--skip-existing]`（JSON 支持 `segments`/`items`、`id`/`seg_id`、`text`/`narr`、`voice`/`speaker`、`language`、`output`、`seed`；有 `id` 时输出 `<out-dir>/<id>.wav`）
  - `voices [--json]`、`clone --name ... --audio ref.wav --transcript "..." --language zh`
- 服务：`<repo>/bin/neuvoicesd -f etc/neuvoices.yaml`，默认 `127.0.0.1:8888`
  - `GET /api/v1/health` → `{"ok":true,"engineReady":true,"version":"0.1.0"}`
  - `POST /api/v1/synthesize`：body `{"text","voice","language","seed"}`（protojson；未登录时需 API Key）
  - `POST /v1/audio/speech`：body `{"model":"tts-1","input","voice","language","response_format":"wav"}`（`response_format` 仅支持 wav）
  - `GET /api/v1/voices`、`POST /api/v1/voices/clone`：同样接受 API Key（owner `local`）
  - 响应头：`X-Neuvoices-Sample-Rate=24000`、`X-Neuvoices-Duration`、`X-Neuvoices-Seed`、`X-Neuvoices-Words`、`X-Neuvoices-Cut-Short`
  - 错误 JSON：`{"code","message"}`；`401 UNAUTHENTICATED`、`429 BUSY`（1 秒后重试）、`429 RATE_LIMITED`（按 `Retry-After` 等待）、`429 TOO_MANY_CONCURRENT`、`400 INVALID_ARGUMENT/TEXT_TOO_LONG`、`503 ENGINE_ERROR`
- 鉴权配置：`etc/neuvoices.yaml` 的 `Auth.APIKey: ${NEUVOICES_API_KEY}`；为空时 API Key 请求一律 401。`NEUVOICES_API_KEY` 必须与服务端环境变量一致。

## 安装 skill 与路径解析

```bash
# 推荐：软链到全局 skill 目录（脚本 realpath 后能自动找到仓库根目录）
ln -sfn <repo>/skills/neuvoices-tts ~/.agents/skills/neuvoices-tts
# 或执行仓库脚本
<repo>/scripts/install_skill.sh
```

- 脚本定位仓库：`NEUVOICES_ROOT` → 脚本真实路径向上找含 `go.mod` + `cmd/neuvoices` 的目录 → cwd / `/opt/neuvoices`。
- 路径默认值：`models` 或 `../neutts-mini-1`、`assets/voices`、`assets/neutts-data`、`data`；可用 `NEUVOICES_MODEL_DIR` / `NEUVOICES_VOICES_DIR` / `NEUVOICES_FRONTEND_DATA_DIR` / `NEUVOICES_DATA_DIR` 覆盖。
- 如果 skill 是复制而非软链安装，需设置 `NEUVOICES_ROOT`。
- CLI 默认从 cwd 找模型与资源；脚本始终传绝对路径，故可在任意目录运行。

## 必须遵守的坑

1. **清代理**：合成前移除所有 `*_PROXY`，设 `NO_PROXY=127.0.0.1,localhost`；代理会劫持本地 API 或导致连接失败。脚本自动处理。
2. **串行 + 单引擎**：引擎全局互斥；同时跑常驻服务和多个 CLI 会占双份内存。服务已运行且配置了 API Key 时优先 `--engine api`；否则用 CLI。
3. **不要 nohup 后台起服务**：沙箱下会被杀；需要常驻时用 systemd/Docker 或已有 `scripts/dev.sh`，脚本不负责拉起 `neuvoicesd`。
4. **临时文件零删除**：固定路径覆盖写（`.neuvoices_batch.json`、`.fix_tmp/`、`*.tmp.wav`），避免批量删除触发沙箱确认。
5. **长段与上限**：服务端单请求 ≤600 字符、约 30 秒会截断（`cut_short`）；长旁白段按 ≤60 字拆块合成再拼回。
6. **克隆音色隔离**：Web 上传的音色在 `<data-dir>/voices/<userId>/`，仅登录用户可见；CLI/API Key 用 `<data-dir>/voices/local/`。参考音频 3–20 秒（推荐 5–8 秒），文字稿必须逐字一致，语种与录音一致。
7. **音色默认值**：不传 `voice` 时引擎按语言取首个内置音色；需要指定音色时先 `voices --json` 查名称。
8. **鉴权**：`NEUVOICES_API_KEY` 仅用于本机/受信脚本，不要暴露到公网或写入仓库；公网部署请关闭 `DevLogin` 并使用 HTTPS。

## 质量闸与验收口径

- 语速（中文）：`有效字数 / wav 秒数`，有效字数只数中文/字母/数字。实测 neuvoices 中文默认音色 141 字 → 25.96 s → 5.93 字/秒，与 arktts 正常区间 5.2–6.0 一致；`< 3.5` 判 `SLOW`，`> 8.0` 判 `FAST`。非中文请显式传 `--rate-lo/--rate-hi` 或跳过语速闸。
- 静音空窗：`pause_after_sec` 之和过大在成片形成空窗，建议单段 ≤1.2 s。
- 响度：`--loudnorm -14` 对应 `loudnorm=I=-14:TP=-1:LRA=11`（需 ffmpeg），目标 Integrated −14 LUFS / True Peak −1.0 dBFS。
- 输出：24 kHz mono 16-bit WAV；`mix` 保留输入采样率；后续视频管线如需 48 kHz 可再重采样。

## 典型工作流

```bash
# 0) 冒烟：确认 CLI / 音色可用
<repo>/bin/neuvoices version
<repo>/bin/neuvoices voices --json | head -20

# 1) 合成（跳过已存在 wav，可续跑；先 --cap 2 冒烟）
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  synth --segments narration.json --out-dir audio/ --cap 2
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  synth --segments narration.json --out-dir audio/

# 2) 语速闸
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  check --segments narration.json --audio-dir audio/

# 3) 有异常则拆块修复
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  fix --segments narration.json --audio-dir audio/ --auto

# 4) 复验 + 拼轨 + 响度归一
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  check --segments narration.json --audio-dir audio/
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  mix --segments narration.json --audio-dir audio/ --out narration_full.wav --loudnorm -14
```

API 模式（常驻服务）：

```bash
NEUVOICES_JWT_SECRET=dev-insecure-secret-change-me NEUVOICES_API_KEY=sk-local \
  <repo>/bin/neuvoicesd -f <repo>/etc/neuvoices.yaml &
curl -sS http://127.0.0.1:8888/api/v1/health
NEUVOICES_BASE_URL=http://127.0.0.1:8888 NEUVOICES_API_KEY=sk-local \
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  synth --segments narration.json --out-dir audio/ --engine api
```
