---
name: neuvoices-tts
description: "This skill should be used for local text-to-speech with neuvoices (NeuTTS Mini 1): segmented narration synthesis with per-segment voice/language, skip-existing resume, speed QA, chunk repair, wav mixing/loudnorm, single/batch CLI synthesis, voice cloning, and local REST/OpenAI-compatible speech API. Trigger phrases: neuvoices、NeuTTS、TTS 旁白、本地语音合成、多语种 TTS、克隆音色、语速异常、整块快读、分段音频拼接、/v1/audio/speech."
agent_created: true
---

# Neuvoices TTS

## Overview

Local TTS powered by NeuTTS Mini 1 (`runtime/` + `internal/tts`), supporting 9 languages (en/fr/de/es/pt/it/ko/zh/ja), 22 built-in voices, voice cloning, streaming, CLI, and an HTTP/WebSocket web service. Compared with `arktts-narration` (Chinese-only 3 voices, ONNX `/v1/audio/speech` on port 8024), neuvoices adds multi-language synthesis, custom cloned voices, native 24 kHz output, an offline CLI that needs no resident server, and an OpenAI-compatible REST endpoint with API Key auth.

For AI tools there are two entry points:

- **CLI** (`bin/neuvoices`): zero-config, offline, no auth. The narration scripts default to CLI.
- **Local service API** (`bin/neuvoicesd` + `NEUVOICES_API_KEY`): resident model, `POST /api/v1/synthesize` and OpenAI-compatible `POST /v1/audio/speech` returning `audio/wav`. The narration scripts use API mode when `NEUVOICES_BASE_URL` (and `NEUVOICES_API_KEY`) is set, or with `--engine api`.

This skill is not a wrapper for hosted TTS; all synthesis runs locally through libneutts.

## When to use

Use this skill when a task involves any of the following:

- Turning a segmented narration JSON into per-segment WAVs and a final narration track with neuvoices.
- Choosing different built-in or cloned voices/languages per segment.
- Checking whether generated WAVs are too slow, truncated, or read too fast (rate QA).
- Repairing abnormal long segments by splitting them into chunks and concatenating them back.
- Concatenating segment WAVs with `pause_after_sec` and optional `-14 LUFS` loudnorm.
- Single/batch CLI synthesis, voice cloning, or calling the local neuvoices REST API from scripts/agents.

Read `references/setup_and_pitfalls.md` before first use in a new environment or whenever synthesis/health/auth fails.

## Environment

Scripts resolve the repo automatically in this order: `NEUVOICES_ROOT` → symlink target/parent of the script containing `go.mod` + `cmd/neuvoices` → cwd / `/opt/neuvoices`. Overridable env vars:

- `NEUVOICES_ROOT` — repo root (e.g. `/opt/neuvoices` or `~/learnspace/neuphonic/neuvoices`).
- `NEUVOICES_BIN` — CLI binary (default `<root>/bin/neuvoices`; build with `make cli`).
- `NEUVOICES_MODEL_DIR` — model dir (default `<root>/models` or `<root>/../neutts-mini-1`; needs 3 `.gguf` + `japanese/`).
- `NEUVOICES_DATA_DIR` — data dir for cloned voices (`<root>/data`; CLI clones live in `voices/local/`).
- `NEUVOICES_BASE_URL` / `NEUVOICES_API_URL` — e.g. `http://127.0.0.1:8888` to use API mode.
- `NEUVOICES_API_KEY` — must match server `Auth.APIKey` (`NEUVOICES_API_KEY` env of `neuvoicesd`).
- `NEUVOICES_PRONUNCIATIONS` — optional JSON pronunciation dictionary inherited by CLI and server, e.g. `{"A股":"诶股"}`; CLI also accepts `--pronunciation 'A股=诶股'`.

Preflight:

1. Check CLI exists: `<root>/bin/neuvoices version`; if missing run `make cli` in repo root.
2. List voices: `<root>/bin/neuvoices voices --json` (builtin 22 + cloned; `language` codes `en/fr/de/es/pt/it/ko/zh/ja`).
3. For API mode, verify `GET <base>/api/v1/health` returns `{"ok":true,"engineReady":true,...}` and API key matches. Never expose the API to untrusted networks.

## Bundled reference voices (Chinese male / female)

The skill ships two ready-to-use Chinese reference voices under `assets/reference_voices/` (accessible via `~/.agents/skills/neuvoices-tts/assets/reference_voices/`):

| Voice name (`--voice`) | Reference WAV | Transcript (`*.txt`) | Format |
| --- | --- | --- | --- |
| `zh_female_ref` | `zh_female_ref.wav` | 但说实话，你最大的敌人根本不是金融知识不够，而是你自己的大脑。 | zh · 6.0 s · 24 kHz mono 16-bit |
| `zh_male_ref` | `zh_male_ref.wav` | 今天咱们要聊一个极其迷人，甚至可以说是有点颠覆常识的生物学谜题。 | zh · 5.7 s · 24 kHz mono 16-bit |

Each voice also includes a pre-cloned `.mtv` + `.json` sidecar, so it works without the voice encoder. `neuvoices_narration.py synth/fix` automatically copies them into `<data-dir>/voices/local/` (default `<repo>/data/voices/local/`), so `--voice zh_female_ref` / `zh_male_ref` works out of the box. For direct CLI use without the script, install once:

```bash
mkdir -p <repo>/data/voices/local
cp ~/.agents/skills/neuvoices-tts/assets/reference_voices/zh_*_ref.{mtv,json} <repo>/data/voices/local/
```

```bash
# narration pipeline: global voice or per-segment voice
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  synth --segments narration.json --out-dir audio/ --voice zh_female_ref
# per-segment: {"seg_id": "001", "text": "……", "voice": "zh_male_ref", "language": "zh"}

# direct CLI (needs the voices installed once, as above)
<repo>/bin/neuvoices synth --text "你好，欢迎收听。" --voice zh_male_ref --language zh --output out.wav

# re-clone from the bundled raw reference audio if needed
<repo>/bin/neuvoices clone --name zh_female_ref \
  --audio ~/.agents/skills/neuvoices-tts/assets/reference_voices/zh_female_ref.wav \
  --transcript "但说实话，你最大的敌人根本不是金融知识不够，而是你自己的大脑。" \
  --language zh --say "试听文本"
```

API mode (`--engine api`) resolves voices on the server: the default local server shares `<repo>/data` so the auto-installed voices are visible; for a remote server, copy the `.mtv`/`.json` into its `<data-dir>/voices/local/` or clone via `POST /api/v1/voices/clone` with the API Key.

## Input contract

Accept a JSON list, or an object containing `segments` or `items`. Each segment:

- `seg_id` or `id`: stable identifier, required for narration outputs; output becomes `<id>.wav`.
- `text` or `narr`: narration text (non-empty).
- `voice` or `speaker` (optional): overrides the global voice for that segment.
- `language` (optional): overrides the global language (default `zh` in the scripts).
- `seed` (optional): fixed random seed for this segment.
- `pause_after_sec` (optional): silence inserted after the segment when mixing.

Example:

```json
{
  "segments": [
    {"seg_id": "001", "text": "第一段旁白。", "pause_after_sec": 0.3},
    {"seg_id": "002", "text": "第二段旁白。", "language": "zh", "pause_after_sec": 0.2}
  ]
}
```

## Workflow (narration pipeline)

The script path in examples assumes the skill is installed at `~/.agents/skills/neuvoices-tts` (symlink to `<repo>/skills/neuvoices-tts`); adjust to the actual path.

### 1. Synthesize

```bash
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  synth --segments /path/to/narration.json --out-dir /path/to/audio/ --cap 2
```

Smoke-test with `--cap 2` first, then rerun without `--cap`. Existing non-empty WAVs are skipped by default (resume-friendly); add `--force` to overwrite. Exit code 1 means some segments failed (missing WAVs).

- Default engine is `cli` (offline). For resident API mode add `--engine api --api-url http://127.0.0.1:8888 --api-key "$NEUVOICES_API_KEY"` or export `NEUVOICES_BASE_URL` / `NEUVOICES_API_KEY`.
- Options: `--voice`, `--language`, `--seed`, `--force`.
- Output is 24 kHz mono 16-bit PCM WAV (`<out-dir>/<seg_id>.wav`).

### 2. Check speed

```bash
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  check --segments /path/to/narration.json --audio-dir /path/to/audio/
```

Interpretation (Chinese narration, effective chars = CJK/letters/digits):

- Normal: about `5.2–6.0` chars/second (calibrated on neuvoices: 141 chars → 25.96 s → 5.93 chars/s).
- `< 3.5` → `SLOW`: likely stutter/truncation.
- `> 8.0` → `FAST`: likely fast/merged reading.
- `MISSING`: WAV not generated.

`--json` prints machine-readable JSON. For non-Chinese languages pass explicit `--rate-lo/--rate-hi` or skip the gate.

### 3. Repair abnormal segments

```bash
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  fix --segments /path/to/narration.json --audio-dir /path/to/audio/ --auto
```

Use `--segs 002 015` to target specific IDs, `--chunk-max 60` (default) for stricter chunking. Always rerun `check` after repair.

### 4. Mix the final track

```bash
python3 ~/.agents/skills/neuvoices-tts/scripts/neuvoices_narration.py \
  mix --segments /path/to/narration.json --audio-dir /path/to/audio/ \
  --out /path/to/narration_full.wav --loudnorm -14
```

`pause_after_sec` is honored; keep total silence per segment ≤ 1.2 s to avoid empty gaps. Basic mixing is pure Python (stdlib `wave`, no ffmpeg); `--loudnorm` requires `ffmpeg` (`-af loudnorm=I=-14:TP=-1:LRA=11`). Output keeps the native 24 kHz mono 16-bit format.

## Direct CLI and API usage

Single / batch / clone with CLI:

```bash
BIN=<repo>/bin/neuvoices
$BIN synth --text "你好，欢迎收听的节目。" --language zh --output out.wav
$BIN synth --input tasks.jsonl --out-dir out/ --skip-existing   # 任务行含 text/voice/language/output/seed
$BIN synth --input narration.json --out-dir out/ --language zh  # 直接吃分段 JSON（segments/items、seg_id/id）
$BIN voices --json
$BIN clone --name zh_ref --audio ref.wav --transcript "逐字文字稿" --language zh --say "试听文本"
```

Cloned voice created by CLI is saved under `<data-dir>/voices/local/<name>.mtv`; use it with `--voice <name>` in CLI, or from the API when authenticated with `NEUVOICES_API_KEY` (identity = `local`). Web-uploaded clones belong to the logged-in user and require a session Cookie.

Local REST API:

```bash
# 启动（或已在运行的服务）；Auth.APIKey 来自 NEUVOICES_API_KEY
NEUVOICES_JWT_SECRET=dev-insecure-secret-change-me NEUVOICES_API_KEY=sk-local \
  ./bin/neuvoicesd -f etc/neuvoices.yaml

curl -sS -X POST http://127.0.0.1:8888/api/v1/synthesize \
  -H "X-API-Key: sk-local" -H "Content-Type: application/json" \
  -d '{"text":"你好，欢迎使用本地语音服务。","language":"zh"}' -o out.wav

curl -sS -X POST http://127.0.0.1:8888/v1/audio/speech \
  -H "Authorization: Bearer sk-local" -H "Content-Type: application/json" \
  -d '{"model":"tts-1","input":"Hello from neuvoices.","language":"en","response_format":"wav"}' -o hello.wav
```

Response headers: `X-Neuvoices-Sample-Rate`, `X-Neuvoices-Duration` (seconds), `X-Neuvoices-Seed`, `X-Neuvoices-Words`, `X-Neuvoices-Cut-Short`. Errors are JSON `{"code","message"}`; `401 UNAUTHENTICATED`, `429 BUSY` (retry after 1s), `429 RATE_LIMITED` / `429 TOO_MANY_CONCURRENT` (per-user limits configured by server `RateLimit`), `400 TEXT_TOO_LONG / INVALID_ARGUMENT`, `503 ENGINE_ERROR`. `GET /api/v1/voices` and `POST /api/v1/voices/clone` also accept API Key (owner `local`).

## Non-negotiable rules

- Strip every `*_PROXY` and set `NO_PROXY=127.0.0.1,localhost`; proxies hijack localhost API requests. The narration script does this automatically.
- Keep all synthesis serial. Engine inference is serialized; a resident `neuvoicesd` plus heavy CLI runs doubles memory. Prefer one engine at a time; use `--engine api` when the service is already running.
- Do not start servers with `nohup ... &` under sandboxed agents; prefer CLI or a managed process/service. When reusing an already-listening server, do not stop it afterward.
- Never delete per-segment temp files inside a loop; overwrite fixed temp paths (`.neuvoices_batch.json`, `.fix_tmp/`, `*.tmp.wav`) to avoid sandbox bulk-delete confirmations.
- Limits: REST/WS service rejects texts > 600 chars and synthesis caps around 30 s per request (`cut_short` header/flag). Chunk long text (default 60 chars) rather than sending a huge paragraph.
- Chinese TTS reads Latin letters/digits literally; add pronunciation rules such as `{"A股":"诶股"}` via `TTS.Pronunciations` / `NEUVOICES_PRONUNCIATIONS` (or rewrite the segment text) and verify numbers/dates pronunciation in QA if critical.
- Rate QA is per voice: male/female or cloned voices may differ; don't rely only on the global average.
- Cloned voice quality depends on 5–8 s clean reference audio with a verbatim transcript; use 3–20 s WAV and the exact same language. Never expose `Auth.APIKey` publicly.

## Resources

### scripts/

- `neuvoices_narration.py` — `synth` / `check` / `fix` / `mix` narration pipeline; supports CLI and API engines; pure-stdlib WAV handling (ffmpeg only for `--loudnorm`).

### assets/reference_voices/

- `zh_female_ref.wav` / `.txt` — bundled female Chinese reference audio (~6.0 s) and verbatim transcript.
- `zh_male_ref.wav` / `.txt` — bundled male Chinese reference audio (~5.7 s) and verbatim transcript.
- `zh_female_ref.mtv` / `.json`, `zh_male_ref.mtv` / `.json` — pre-cloned voices (auto-installed into `<data-dir>/voices/local/` by the narration script).

### references/

- `setup_and_pitfalls.md` — arktts vs neuvoices comparison, endpoints/auth, environment setup, failure signatures, calibration, and acceptance thresholds.
