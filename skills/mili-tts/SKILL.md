---
name: mili-tts
description: "This skill should be used for local text-to-speech with mili-tts (Apache-2.0, 中文/英文/中英混读, 24 kHz): single synthesis, segmented narration JSON with per-segment voice/speed/pitch, skip-existing resume, speed QA, WAV mixing and optional loudnorm, using the 3 built-in voices suqing/linxi/luchuan. Trigger phrases: mili-tts、mili TTS、本地中文语音合成、中英混读 TTS、苏晴、林溪、陆川、mili-tts 旁白、分段音频拼接、轻量 TTS CLI."
agent_created: true
---

# mili-tts

## Overview

mili-tts 是一个面向端侧的轻量级双语（中文 / 英文 / 中英混读）语音合成系统：5.07 MB 冻结主干 + 3 个约 126 KiB 的音色适配器（苏晴、林溪、陆川）+ 约 1.88 MB 多音字与停顿模型 `mili-yomi-zh`，输出 24 kHz 单声道 WAV，代码、模型与音色均以 Apache-2.0 开放。

本 skill 提供一个**零 Python / PyTorch 依赖**的本地 CLI：Node.js 直接加载 mili-tts 的 WebAssembly 运行时和 GGUF 模型，完全离线、无需启动后端服务、无需鉴权，单核合成速度约为实时的 17–30 倍。skill 自带完整 `assets/`（约 16 MB：WASM 运行时 + `trunk` / `yomi` 模型 + 苏晴/林溪/陆川三个音色适配器 + Apache-2.0 许可），把整个 `skills/mili-tts` 目录复制到任意机器即可独立分发使用，不依赖 neuvoices 仓库或网络。

- 上游模型：<https://huggingface.co/kevinzhow/mili-tts>
- 上游代码与演示：<https://github.com/kevinzhow/mili-tts>
- 本仓库已把演示版运行时与模型放在 `neuvoices/web/public/mili/`（含 `LICENSE` / `NOTICE`）

与 `neuvoices-tts` skill 的关系：需要 9 种语言、22 个内置音色、克隆音色、流式播放或本地 HTTP API 时用 `neuvoices-tts`；需要极轻量、启动快、纯中文/英文/中英混读的离线合成时用本 skill。

## When to use

- 用 mili-tts 把单条文本合成为 WAV（支持中文、英文、中英混读）。
- 把分段旁白 JSON 批量合成为多段 WAV，并支持按段指定音色、语速、音调、段后停顿。
- 中断后续跑（默认跳过已存在 WAV），抽查语速是否异常，再把多段 WAV 拼成整条旁白并可做 loudnorm。
- AI 工具/脚本需要一个无服务器、无网络、无额外依赖的本地中文语音合成 CLI。

不适用：多语种（日/韩/法/德等）、音色克隆、词级时间轴、流式 WebSocket 接口 —— 这些请用 `neuvoices-tts` skill。

## Environment

- 需要 **Node.js ≥ 18**（已验证 v22.23.2；需要 WebAssembly SIMD；无需 npm install）。
- 运行时资源自动按以下顺序解析：
  1. 环境变量 `MILI_TTS_ASSETS` 指向的目录（需包含 `files.json` 与 `bin/`）
  2. **skill 自带的 `assets/` 目录（默认，独立分发版已包含完整 WASM 运行时、模型与 3 个音色）**
  3. neuvoices 仓库内的 `web/public/mili/`（兼容仓库内开发布局的兜底路径）
  4. 当前目录的 `web/public/mili/` 或 `../neuvoices/web/public/mili/`
- 可选环境变量：
  - `MILI_TTS_VOICE` — 默认音色（`suqing` / `linxi` / `luchuan`），默认 `suqing`
  - `MILI_TTS_ASSETS` — 覆盖运行时/模型资源目录
  - `FFMPEG` — `mix --loudnorm` 使用的 ffmpeg 可执行文件路径（默认 `ffmpeg`）
  - `NEUVOICES_ROOT` — 仓库根目录（辅助定位 `web/public/mili`）

Preflight：

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs voices
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs help
```

如果提示找不到运行时资源，见 `references/setup_and_pitfalls.md`。

## Voices

| `--voice`（别名） | 中文名 | 性别 | 说明 |
| --- | --- | --- | --- |
| `suqing`（苏晴） | 苏晴 | 女声 | 清亮女声（默认） |
| `linxi`（林溪） | 林溪 | 女声 | 温柔女声 |
| `luchuan`（陆川） | 陆川 | 男声 | 沉稳男声 |

语言自动处理：同时支持中文、英文与中英混读，无需指定 `language`。输出固定为 24 kHz 单声道 16-bit WAV。

## Usage

脚本路径：`~/.agents/skills/mili-tts/scripts/mili_tts.mjs`（下文简写为 `mili_tts.mjs`）。

### 单条合成

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs synth \
  --text "你好，欢迎收听今天的节目。今天的 meeting 改到下午三点。" \
  --voice suqing --speed 1.0 --pitch 0 \
  --output out/hello.wav
```

- `--voice` / `-v`：`suqing`、`linxi`、`luchuan` 或中文名；默认 `suqing`
- `--speed`：语速倍率，默认 `1.0`（范围 0.25–4，会再乘模型按语言给出的默认速度）
- `--pitch`：音调，单位半音，默认 `0`（范围 -12–12；±2 即可听出明显变化）
- `--output` / `-o`：输出 WAV 路径（自动创建目录）

### 分段旁白批量合成

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs synth \
  --segments narration.json --out-dir audio/ --voice suqing
```

`narration.json` 兼容以下结构（顶层数组，或 `{"segments":[...]}` / `{"items":[...]}`）：

```json
{
  "segments": [
    { "seg_id": "001", "text": "你好，欢迎收听今天的节目。", "voice": "suqing", "pause_after_sec": 0.35 },
    { "seg_id": "002", "text": "这是 mili tts 在本地生成的中文语音。", "voice": "luchuan", "speed": 1.1 },
    { "id": "003", "narr": "Good morning，这是 linxi 的中英混读示例。", "speaker": "linxi", "pitch": 2 }
  ]
}
```

字段别名：`seg_id`/`id`（缺失时按 `001` 递增）、`text`/`narr`、`voice`/`speaker`、`speed`、`pitch`、`pause_after_sec`。

- 输出文件：`<out-dir>/<id>.wav`
- 默认跳过已存在 WAV 以便续跑；加 `--force` 强制覆盖重合成
- `--cap N` 只处理前 N 段（冒烟测试）
- `--json` 输出结构化摘要（不混入普通日志），便于脚本/Agent 解析
- 音色/语速/音调：段内字段优先，否则用命令行全局值 / 环境变量

### 语速质检

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs check \
  --segments narration.json --audio-dir audio/
```

- 统计有效字数（中文/字母/数字，忽略空白和标点）÷ WAV 时长
- 默认正常区间 `3.5–7.5 字/秒`，可用 `--rate-lo` / `--rate-hi` 调整
- 标记 `OK` / `SLOW` / `FAST` / `MISSING` / `INVALID`；有异常时返回码为 1
- 异常段可调整该段 `speed` 后加 `--force` 重合成

### 拼轨与响度归一化

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs mix \
  --segments narration.json --audio-dir audio/ \
  --out audio/final.wav --loudnorm -16
```

- 按 JSON 段顺序拼接 `<audio-dir>/<id>.wav`，并按 `pause_after_sec` 插入静音
- 不传 `--loudnorm` 时零外部依赖（纯 Node 写 WAV）
- 传 `--loudnorm <LUFS>`（如 `-16` 或 `-14`）时调用 ffmpeg，`--tp` 默认 `-1.0` dBFS

### 音色列表

```bash
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs voices --json
```

## Limitations & notes

- 仅支持中文、英文及中英混读；不支持日语、韩语等其他语言（用 `neuvoices-tts`）。
- 三个音色为模型自带，不支持克隆自定义音色。
- 无词级时间戳/拼音高亮输出；如需时间戳用 `neuvoices-tts`。
- 文本会在内部按句切分并自动补句间停顿；长文本可直接传入，但单句过长时建议自行按标点分段。
- 首次调用会加载约 11.5 MB 运行时/模型到内存（约 100–200 ms），之后同一进程内复用；每段/每句合成远快于实时。
- `check` 的「字/秒」是启发式指标，中英混读或短句可能偏离阈值，请结合阈值参数与人工试听。
- `mix` 要求所有 WAV 采样率/声道/位深一致（本 CLI 输出均为 24 kHz 单声道 16-bit PCM）。
- 运行时和模型来自 mili-tts 官方发布（Apache-2.0），详见 `web/public/mili/LICENSE` 与 `NOTICE`。

## Resources

- `scripts/mili_tts.mjs` — 本地 CLI 主脚本（`voices` / `synth` / `check` / `mix`）
- `assets/` — 独立分发的完整运行时：`files.json`、`bin/`（`simd` / `relaxed` WASM + trunk + yomi + suqing / linxi / luchuan 三个音色）、`LICENSE`、`NOTICE`
- `references/setup_and_pitfalls.md` — 资源定位、模型来源、离线部署、常见报错与性能参数
- 上游参考：<https://huggingface.co/kevinzhow/mili-tts> · <https://github.com/kevinzhow/mili-tts>
