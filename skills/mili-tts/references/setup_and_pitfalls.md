# mili-tts skill — 运行环境、资源与常见问题

## 1. 运行方式与依赖

- 入口脚本：`scripts/mili_tts.mjs`（Node ESM，可直接执行 `node scripts/mili_tts.mjs ...`）
- 依赖：Node.js ≥ 18（本机验证 v22.23.2）；不需要 `npm install`、不需要 Python/PyTorch/ffmpeg（仅 `mix --loudnorm` 需要 ffmpeg）
- 原理：Node.js 加载 mili-tts 官方 WebAssembly 运行时 `bin/simd-*.wasm` + `files.json` 描述的三类 GGUF 文件：
  - `trunk-*.gguf`（约 5.07 MB，冻结双语主干，中文/英文/中英混读）
  - `yomi-*.gguf`（约 1.88 MB，多音字与停顿模型 `mili-yomi-zh`）
  - `<voice>-*.film.gguf`（约 126 KiB / 个，苏晴、林溪、陆川三个音色适配器）
- 完全本地离线：运行时不发起任何网络请求；模型加载后常驻进程内存（Workers 中约 70+ MiB）。
- 独立分发：skill 自带 `assets/`（约 16 MB，含 `files.json`、`bin/` 下 WASM 运行时、主干、yomi、3 个音色适配器以及 `LICENSE` / `NOTICE`）。把整个 `skills/mili-tts/` 目录复制或打包到任意机器即可使用，无需 neuvoices 仓库、无需安装依赖。
- 输出：24 kHz、单声道、16-bit PCM WAV。

## 2. 资源目录解析

脚本按顺序查找同时包含 `files.json` 和 `bin/` 的目录：

1. `$MILI_TTS_ASSETS`
2. `<skill>/assets/`（当前默认，已内置完整运行时与模型）
3. 通过 skill 真实路径推导出的 `<neuvoices 仓库>/web/public/mili/`（仓库内布局兜底）
4. `./web/public/mili`、`../neuvoices/web/public/mili`

本机通过 `~/.agents/skills/mili-tts` 软链命中 skill 自带的 `assets/`，无需额外配置；网页端使用仓库里的 `web/public/mili/`，两处为同一版本的上游 Apache-2.0 资源。

独立分发到其他机器/项目：

```bash
# 直接复制整个 skill（含 assets 模型与 WASM），或打包
cp -R ~/.agents/skills/mili-tts /target/skills/mili-tts
# 或（注意用 -L 跟随软链打包真实文件）
tar -czLf mili-tts-skill.tar.gz -C ~/.agents/skills mili-tts

# 目标机器只需要 Node.js >= 18；若要用自定义资源位置，可设置 MILI_TTS_ASSETS
export MILI_TTS_ASSETS=/path/to/mili-runtime   # 内含 files.json 与 bin/
```

资源来源与许可：

- 模型权重：<https://huggingface.co/kevinzhow/mili-tts>（Apache-2.0，三个音色、主干与 `mili-yomi-zh`）
- 运行时与演示页：<https://github.com/kevinzhow/mili-tts> / <https://kevinzhow.github.io/mili-tts/>
- 本仓库文件：`web/public/mili/`，保留上游 `LICENSE` 与 `NOTICE`
- 上游还提供 Python 包（`pip install -e .`，命令 `mili-tts-zh`）用于训练、`add-voice`、`export-gguf` 等；本 CLI 只使用推理运行时，不包含训练功能。

## 3. 常用验证命令

```bash
# 查看音色与资源目录
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs voices --json

# 单条冒烟测试
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs synth \
  --text "你好，欢迎使用 mili tts。" --voice suqing --output /tmp/mili-test.wav

# 分段 → 质检 → 拼轨
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs synth --segments narration.json --out-dir audio/
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs check --segments narration.json --audio-dir audio/
node ~/.agents/skills/mili-tts/scripts/mili_tts.mjs mix --segments narration.json --audio-dir audio/ --out audio/final.wav --loudnorm -16
```

本机实测参考（Apple Silicon / Node 22）：

- 模型加载：约 100 ms
- 单条 6.88s 音频（中英混读）：合成约 125 ms
- 分段 3 段（每段 2.8–4.3s）：单段合成 50–75 ms
- 相对实时约 17–30 倍（具体取决于 CPU 与句长）

## 4. 常见报错与处理

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `找不到 mili-tts 运行时资源（files.json + bin/）` | 资源目录未命中 | 设置 `MILI_TTS_ASSETS` 或把 `neuvoices/web/public/mili` 复制到 skill 的 `assets/` |
| `未知音色 xxx，可选：...` | 音色名拼错 | 使用 `suqing` / `linxi` / `luchuan`（或中文名 苏晴/林溪/陆川） |
| `文本为空，无法合成` / `这段文字里没有可以朗读的内容` | 文本为空或只有空白/符号 | 提供有效中文或英文文本 |
| `SyntaxError` / `WebAssembly` 相关错误 | Node 版本过旧（无 ESM 或 WASM SIMD） | 升级到 Node ≥ 18（推荐 20/22） |
| `The operation was aborted` / 文件损坏 | `bin/` 中资源不完整 | 校验 `files.json` 列出的文件大小，重新复制 `web/public/mili/bin/` |
| `mix --loudnorm` 报 `ffmpeg 不可用` | 未安装 ffmpeg 或不在 PATH | 安装 ffmpeg 或设置 `FFMPEG=/path/to/ffmpeg`；不需要响度归一化时去掉 `--loudnorm` |
| `WAV 格式不一致，无法拼接` | 混入了非 24 kHz/单声道/16-bit 的 WAV | 只用本 CLI 生成的 WAV，或先统一重采样/位深 |
| `check` 把正常段标为 `SLOW`/`FAST` | 短句、停顿多、中英混读导致字/秒波动 | 用 `--rate-lo` / `--rate-hi` 调整阈值，或人工试听；语速异常可改该段 `speed` 后 `--force` 重合成 |
| `--loudnorm -14` 被解析异常 | 需要给 `--loudnorm` 提供数值 | 写成 `--loudnorm -16` 或 `--loudnorm=-16` |

## 5. 参数与行为约定

- `synth --segments`：默认跳过已存在 `<out-dir>/<id>.wav`（续跑）；`--force` 覆盖；`--cap N` 只处理前 N 段
- 段内字段优先于命令行：`voice`/`speaker`、`speed`、`pitch`、`pause_after_sec`
- `speed` 是倍率（默认 1.0），内部会再乘模型按语言给出的默认速度（中文约 0.98、英文约 0.92、混读约 0.95），最终限制在 0.25–4
- `pitch` 单位为半音，内部转换为 `ln(2)/12 * 半音` 传给模型；±2 即有明显音高变化
- 句间停顿：模型按句合成，脚本沿用官方演示 `reading.js` 的 `rest()` 规则按标点/换行补静音（逗号约 0.25s、句号约 0.5s、换行约 0.75s，再除以该句有效语速）
- 输出文件默认写入指定路径，自动创建父目录；单条模式未指定 `--output` 会报错

## 6. 与 neuvoices-tts skill 的分工

- `mili-tts`（本 skill）：中文 / 英文 / 中英混读；3 个固定音色；极轻量、零依赖、启动快；适合纯中文旁白、中英混读、快速离线批量合成
- `neuvoices-tts`：NeuTTS Mini 1；9 种语言、22 个内置音色 + 克隆音色、词级时间戳、流式 WebSocket 与本地 HTTP API；适合多语种、需要克隆或时间戳的场景
