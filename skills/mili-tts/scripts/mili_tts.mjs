#!/usr/bin/env node
// mili-tts 本地 CLI：Node 直接加载 WASM 运行时与 GGUF 模型，无需 Python / PyTorch / 网络。
// 支持中文、英文与中英混读，输出 24 kHz 单声道 16-bit WAV。

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { spawnSync } from 'node:child_process'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const SKILL_DIR = path.resolve(SCRIPT_DIR, '..')

const VOICES = [
  { id: 'suqing', label: '苏晴', gender: '女声', desc: '清亮女声', aliases: ['苏晴', 'suqing'] },
  { id: 'linxi', label: '林溪', gender: '女声', desc: '温柔女声', aliases: ['林溪', 'linxi'] },
  { id: 'luchuan', label: '陆川', gender: '男声', desc: '沉稳男声', aliases: ['陆川', 'luchuan'] },
]

const DEFAULT_RATE_LO = 3.5
const DEFAULT_RATE_HI = 7.5

function log(args, scope, msg) {
  if (!args.json) console.log(`[${scope}] ${msg}`)
}

function clamp(n, lo, hi) {
  return Math.min(hi, Math.max(lo, n))
}

function toNumber(value, fallback, name) {
  if (value === undefined || value === null || value === '') return fallback
  const n = Number(value)
  if (!Number.isFinite(n)) throw new Error(`${name} 需要是数字，收到：${value}`)
  return n
}

function normalizeVoice(input, fallback = 'suqing') {
  const raw = String(input || '').trim()
  if (!raw) return fallback
  const key = raw.toLowerCase()
  for (const v of VOICES) {
    if (v.id === key || v.aliases.some((a) => a.toLowerCase() === key)) return v.id
  }
  throw new Error(`未知音色 ${input}，可选：${VOICES.map((v) => `${v.id}(${v.label})`).join('、')}`)
}

function voiceLabel(id) {
  return VOICES.find((v) => v.id === id)?.label ?? id
}

function resolveAssetsDir() {
  const realSkill = fs.realpathSync(SKILL_DIR)
  const candidates = [
    process.env.MILI_TTS_ASSETS,
    path.join(SKILL_DIR, 'assets'),
    path.resolve(realSkill, '../../web/public/mili'),
    process.env.NEUVOICES_ROOT ? path.resolve(process.env.NEUVOICES_ROOT, 'web/public/mili') : null,
    path.resolve(process.cwd(), 'web/public/mili'),
    path.resolve(process.cwd(), '../neuvoices/web/public/mili'),
  ].filter(Boolean)
  for (const dir of candidates) {
    if (fs.existsSync(path.join(dir, 'files.json')) && fs.existsSync(path.join(dir, 'bin'))) {
      return dir
    }
  }
  throw new Error(
    '找不到 mili-tts 运行时资源（files.json + bin/）。请把 neuvoices/web/public/mili 放到 skill 的 assets/ 目录，或设置环境变量 MILI_TTS_ASSETS 指向该目录。',
  )
}

/** 句间停顿：与 mili-tts 演示页 reading.js 的 rest() 一致。 */
function restSeconds(text, sentence, next) {
  const spans = sentence.symbol_spans || []
  let ends
  for (let i = spans.length - 1; i >= 0; i--) {
    if (spans[i]) {
      ends = spans[i].utf16_end
      break
    }
  }
  const nextSpans = next?.symbol_spans || []
  let begins
  for (const sp of nextSpans) {
    if (sp) {
      begins = sp.utf16_start
      break
    }
  }
  if (ends === undefined || begins === undefined) return 0
  if (/[\n\r]/.test(text.slice(ends, begins))) return 0.75
  const mark = sentence.symbols?.[sentence.symbols.length - 2] ?? ''
  return /^[.!?…]$/.test(mark) ? 0.5 : /^[,;]$/.test(mark) ? 0.25 : 0
}

/** 按 reading.js 的 rested() 补齐句尾静音（整帧对齐 hop）。 */
function rested(audio, seconds, sampleRate, hop) {
  if (!seconds || seconds <= 0) return audio
  const size = sampleRate / 100
  let last = -1
  const blocks = Math.ceil(audio.length / size)
  for (let b = blocks - 1; b >= 0; b--) {
    const at = b * size
    const end = Math.min(audio.length, at + size)
    let sum = 0
    for (let i = at; i < end; i++) sum += audio[i] * audio[i]
    const loud = Math.min(1, Math.sqrt(sum / Math.max(1, end - at)) * 4)
    if (loud > 0.04) {
      last = b
      break
    }
  }
  const frames = Math.ceil(((last + 1) * size + seconds * sampleRate - audio.length) / hop)
  if (frames <= 0) return audio
  const out = new Float32Array(audio.length + frames * hop)
  out.set(audio)
  return out
}

class MiliEngine {
  constructor(assetsDir) {
    this.assetsDir = assetsDir
    this.files = null
    this.mod = null
    this.mili = null
    this.sampleRate = 24000
    this.hop = 256
    this.handles = new Map()
  }

  async init() {
    const filesPath = path.join(this.assetsDir, 'files.json')
    this.files = JSON.parse(fs.readFileSync(filesPath, 'utf8'))
    const wasmRel = this.files.simd?.wasm?.name
    const glueRel = this.files.simd?.glue
    if (!wasmRel || !glueRel) throw new Error('mili-tts files.json 缺少 simd 运行时信息')
    const wasmBytes = fs.readFileSync(path.join(this.assetsDir, wasmRel))
    const glueUrl = pathToFileURL(path.join(this.assetsDir, glueRel)).href
    this.mod = await import(glueUrl)
    await this.mod.default({ module_or_path: wasmBytes })
    this.mili = new this.mod.Mili()
    const yomi = fs.readFileSync(path.join(this.assetsDir, this.files.yomi.name))
    this.mili.load_yomi(yomi)
    this.copyIntoWasm(fs.readFileSync(path.join(this.assetsDir, this.files.trunk.name)))
    this.mili.load_trunk()
    this.sampleRate = this.mili.sample_rate()
    this.hop = this.mili.hop()
  }

  copyIntoWasm(bytes) {
    const at = this.mod.reserve(bytes.length)
    new Uint8Array(this.mod.wasm_memory().buffer, at, bytes.length).set(bytes)
  }

  handleFor(voiceId) {
    if (this.handles.has(voiceId)) return this.handles.get(voiceId)
    const entry = this.files.voices.find((v) => v.voice === voiceId)
    if (!entry) throw new Error(`mili-tts 模型不包含音色 ${voiceId}`)
    const bytes = fs.readFileSync(path.join(this.assetsDir, entry.file.name))
    this.copyIntoWasm(bytes)
    const handle = this.mili.load_adapter()
    this.handles.set(voiceId, handle)
    return handle
  }

  synth(text, { voice = 'suqing', speed = 1.0, pitch = 0 } = {}) {
    const content = String(text || '').trim()
    if (!content) throw new Error('文本为空，无法合成')
    const voiceId = normalizeVoice(voice)
    const speedValue = clamp(Number(speed) || 1.0, 0.25, 4.0)
    const pitchSemis = clamp(Number(pitch) || 0, -12, 12)
    const handle = this.handleFor(voiceId)
    const startedAt = performance.now()
    const sentences = JSON.parse(this.mili.read(content))
    if (!Array.isArray(sentences) || sentences.length === 0) {
      throw new Error('这段文字里没有可以朗读的内容')
    }
    const parts = []
    for (let i = 0; i < sentences.length; i++) {
      const sentence = sentences[i]
      const effectiveSpeed = clamp(speedValue * (sentence.default_speed ?? 1), 0.25, 4.0)
      const speech = this.mili.speak(
        sentence.symbols,
        Uint8Array.from(sentence.tones),
        handle,
        effectiveSpeed,
        (pitchSemis * Math.LN2) / 12,
        0,
      )
      const raw = speech.audio()
      speech.free()
      const pause = restSeconds(content, sentence, sentences[i + 1]) / effectiveSpeed
      parts.push(rested(raw, pause, this.sampleRate, this.hop))
    }
    const total = parts.reduce((n, p) => n + p.length, 0)
    const audio = new Float32Array(total)
    let offset = 0
    for (const part of parts) {
      audio.set(part, offset)
      offset += part.length
    }
    return {
      audio,
      sampleRate: this.sampleRate,
      sentences: sentences.length,
      synthesisMs: Math.round(performance.now() - startedAt),
    }
  }
}

function writeWav16(filePath, samples, sampleRate = 24000) {
  const abs = path.resolve(filePath)
  fs.mkdirSync(path.dirname(abs), { recursive: true })
  const dataSize = samples.length * 2
  const buf = Buffer.alloc(44 + dataSize)
  buf.write('RIFF', 0)
  buf.writeUInt32LE(36 + dataSize, 4)
  buf.write('WAVE', 8)
  buf.write('fmt ', 12)
  buf.writeUInt32LE(16, 16)
  buf.writeUInt16LE(1, 20)
  buf.writeUInt16LE(1, 22)
  buf.writeUInt32LE(sampleRate, 24)
  buf.writeUInt32LE(sampleRate * 2, 28)
  buf.writeUInt16LE(2, 32)
  buf.writeUInt16LE(16, 34)
  buf.write('data', 36)
  buf.writeUInt32LE(dataSize, 40)
  let offset = 44
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]))
    buf.writeInt16LE(Math.round(s * 32767), offset)
    offset += 2
  }
  const tmp = `${abs}.tmp`
  fs.writeFileSync(tmp, buf)
  fs.renameSync(tmp, abs)
}

function wavInfo(filePath) {
  const buf = fs.readFileSync(filePath)
  if (buf.length < 12 || buf.toString('ascii', 0, 4) !== 'RIFF' || buf.toString('ascii', 8, 12) !== 'WAVE') {
    throw new Error(`不是有效的 WAV 文件：${filePath}`)
  }
  let pos = 12
  let fmt = null
  let data = null
  while (pos + 8 <= buf.length) {
    const id = buf.toString('ascii', pos, pos + 4)
    const size = buf.readUInt32LE(pos + 4)
    const body = pos + 8
    if (id === 'fmt ' && size >= 16 && body + 16 <= buf.length) {
      fmt = {
        formatTag: buf.readUInt16LE(body),
        channels: buf.readUInt16LE(body + 2),
        sampleRate: buf.readUInt32LE(body + 4),
        blockAlign: buf.readUInt16LE(body + 12),
        bits: buf.readUInt16LE(body + 14),
      }
    } else if (id === 'data') {
      data = { offset: body, size: Math.min(size, buf.length - body) }
    }
    pos = body + size + (size % 2)
  }
  if (!fmt || !data) throw new Error(`WAV 缺少 fmt/data 段：${filePath}`)
  const bytesPerFrame = fmt.channels * (fmt.bits / 8)
  return {
    ...fmt,
    ...data,
    buffer: buf,
    duration: data.size / (fmt.sampleRate * bytesPerFrame),
  }
}

function mixWavs(items, outPath) {
  const infos = items.map((it) => ({ ...wavInfo(it.path), pause: Number(it.pause) || 0, src: it.path }))
  const first = infos[0]
  if (first.formatTag !== 1 || first.bits !== 16) {
    throw new Error('mix 仅支持 16-bit PCM WAV')
  }
  for (const info of infos) {
    if (info.channels !== first.channels || info.sampleRate !== first.sampleRate || info.bits !== first.bits) {
      throw new Error(`WAV 格式不一致，无法拼接：${info.src}`)
    }
  }
  const parts = []
  for (const info of infos) {
    parts.push(info.buffer.subarray(info.offset, info.offset + info.size))
    if (info.pause > 0) {
      const frames = Math.round(info.sampleRate * info.pause)
      parts.push(Buffer.alloc(frames * info.channels * (info.bits / 8)))
    }
  }
  const pcm = Buffer.concat(parts)
  const header = Buffer.alloc(44)
  header.write('RIFF', 0)
  header.writeUInt32LE(36 + pcm.length, 4)
  header.write('WAVE', 8)
  header.write('fmt ', 12)
  header.writeUInt32LE(16, 16)
  header.writeUInt16LE(1, 20)
  header.writeUInt16LE(first.channels, 22)
  header.writeUInt32LE(first.sampleRate, 24)
  header.writeUInt32LE(first.sampleRate * first.channels * (first.bits / 8), 28)
  header.writeUInt16LE(first.channels * (first.bits / 8), 32)
  header.writeUInt16LE(first.bits, 34)
  header.write('data', 36)
  header.writeUInt32LE(pcm.length, 40)
  const abs = path.resolve(outPath)
  fs.mkdirSync(path.dirname(abs), { recursive: true })
  const tmp = `${abs}.tmp`
  fs.writeFileSync(tmp, Buffer.concat([header, pcm]))
  fs.renameSync(tmp, abs)
  return {
    duration: pcm.length / (first.sampleRate * first.channels * (first.bits / 8)),
    sampleRate: first.sampleRate,
    channels: first.channels,
    bytes: pcm.length,
  }
}

function countChars(text) {
  return (String(text || '').match(/[\u4e00-\u9fffA-Za-z0-9]/g) || []).length
}

function loadSegments(file) {
  const raw = JSON.parse(fs.readFileSync(file, 'utf8'))
  const list = Array.isArray(raw) ? raw : raw.segments || raw.items || []
  if (!Array.isArray(list) || list.length === 0) throw new Error(`${file} 里没有旁白段`)
  return list.map((s, i) => {
    const id = String(s.seg_id ?? s.id ?? String(i + 1).padStart(3, '0')).trim()
    if (!id || id === '.' || id === '..' || /[\\/]/.test(id)) throw new Error(`非法分段 ID: ${id}`)
    return {
      id,
      text: String(s.text ?? s.narr ?? '').trim(),
      voice: String(s.voice ?? s.speaker ?? '').trim(),
      speed: s.speed,
      pitch: s.pitch,
      pause_after_sec: Number(s.pause_after_sec ?? 0) || 0,
    }
  })
}

function parseArgv(argv) {
  const args = { _: [] }
  const aliases = { '-v': 'voice', '-o': 'output', '-h': 'help' }
  const booleans = new Set(['json', 'force', 'skip-existing', 'help', 'quiet'])
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i]
    if (a === '--') {
      args._.push(...argv.slice(i + 1))
      break
    }
    if (a.startsWith('--')) {
      let key = a.slice(2)
      let val
      const eq = key.indexOf('=')
      if (eq >= 0) {
        val = key.slice(eq + 1)
        key = key.slice(0, eq)
      } else if (booleans.has(key)) {
        val = true
      } else {
        val = argv[++i]
        if (val === undefined) throw new Error(`参数 --${key} 缺少值`)
      }
      args[key] = val
    } else if (a.startsWith('-') && a.length === 2) {
      const key = aliases[a] || a.slice(1)
      if (key === 'help' || booleans.has(key)) args[key] = true
      else args[key] = argv[++i]
    } else {
      args._.push(a)
    }
  }
  return args
}

function usage() {
  return `mili-tts 本地语音合成 CLI（中文 / 英文 / 中英混读，24 kHz WAV）

用法：
  mili_tts.mjs voices [--json]
      列出可用音色与模型信息

  mili_tts.mjs synth --text "要朗读的文字" --output out.wav
      [--voice suqing|linxi|luchuan] [--speed 1.0] [--pitch 0] [--json]
      单条文本合成

  mili_tts.mjs synth --segments narration.json --out-dir audio/
      [--voice suqing|linxi|luchuan] [--speed 1.0] [--pitch 0]
      [--force] [--skip-existing] [--cap N] [--json]
      分段 JSON 批量合成（默认跳过已存在 wav；--force 覆盖重合成）

  mili_tts.mjs check --segments narration.json --audio-dir audio/
      [--rate-lo 3.5] [--rate-hi 7.5] [--json]
      语速质检（有效字数 / 秒，异常返回非 0）

  mili_tts.mjs mix --segments narration.json --audio-dir audio/ --out final.wav
      [--loudnorm -14] [--tp -1.0]
      拼接分段 WAV（按 pause_after_sec 插静音），可选 ffmpeg loudnorm

音色别名：suqing/苏晴、linxi/林溪、luchuan/陆川；也可用环境变量 MILI_TTS_VOICE 指定默认音色。
分段 JSON 字段：seg_id|id、text|narr、voice|speaker、speed、pitch、pause_after_sec。
`
}

function cmdVoices(args) {
  const assetsDir = resolveAssetsDir()
  if (args.json) {
    console.log(
      JSON.stringify(
        {
          engine: 'mili-tts',
          sample_rate: 24000,
          languages: ['zh', 'en', 'zh-en'],
          voices: VOICES.map(({ id, label, gender, desc }) => ({ id, label, gender, desc })),
          assets_dir: assetsDir,
        },
        null,
        2,
      ),
    )
    return 0
  }
  log(args, 'voices', `音色列表（${assetsDir}）`)
  for (const v of VOICES) {
    console.log(`  ${v.id.padEnd(8)} ${v.label}  ${v.gender}  ${v.desc}`)
  }
  console.log(' 语言：中文 / 英文 / 中英混读；输出 24 kHz 单声道 16-bit WAV')
  return 0
}

async function makeEngine(args) {
  const assetsDir = resolveAssetsDir()
  const startedAt = performance.now()
  const engine = new MiliEngine(assetsDir)
  await engine.init()
  log(args, 'synth', `模型加载完成（${Math.round(performance.now() - startedAt)} ms，${assetsDir}）`)
  return engine
}

async function cmdSynth(args) {
  const globalVoice = normalizeVoice(args.voice ?? process.env.MILI_TTS_VOICE ?? 'suqing')
  const globalSpeed = toNumber(args.speed, 1.0, '--speed')
  const globalPitch = toNumber(args.pitch, 0, '--pitch')

  if (args.segments) {
    const outDir = args['out-dir']
    if (!outDir) throw new Error('--segments 模式需要 --out-dir')
    const segments = loadSegments(args.segments)
    const cap = args.cap !== undefined ? Math.max(0, Math.trunc(toNumber(args.cap, segments.length, '--cap'))) : segments.length
    const targets = segments.slice(0, cap)
    fs.mkdirSync(path.resolve(outDir), { recursive: true })
    let engine = null
    const ensureEngine = async () => {
      if (!engine) engine = await makeEngine(args)
      return engine
    }
    const files = []
    let skipped = 0
    let failed = 0
    for (const seg of targets) {
      const output = path.join(outDir, `${seg.id}.wav`)
      if (fs.existsSync(output) && !args.force) {
        skipped++
        log(args, 'synth', `${seg.id} 已存在，跳过（--force 覆盖）`)
        files.push({ id: seg.id, output, skipped: true })
        continue
      }
      if (!seg.text) {
        failed++
        log(args, 'synth', `${seg.id} 文本为空，跳过`)
        files.push({ id: seg.id, output, error: 'empty text' })
        continue
      }
      try {
        const voice = normalizeVoice(seg.voice || globalVoice)
        const speed = toNumber(seg.speed, globalSpeed, `${seg.id}.speed`)
        const pitch = toNumber(seg.pitch, globalPitch, `${seg.id}.pitch`)
        const e = await ensureEngine()
        const result = e.synth(seg.text, { voice, speed, pitch })
        writeWav16(output, result.audio, result.sampleRate)
        const duration = result.audio.length / result.sampleRate
        log(
          args,
          'synth',
          `${seg.id} ✅ ${duration.toFixed(2)}s · 音色 ${voiceLabel(voice)} · 速 ${speed} · 调 ${pitch} · 合成 ${result.synthesisMs}ms`,
        )
        files.push({
          id: seg.id,
          output,
          voice,
          speed,
          pitch,
          duration: Number(duration.toFixed(3)),
          chars: countChars(seg.text),
          sentences: result.sentences,
          synthesis_ms: result.synthesisMs,
        })
      } catch (e) {
        failed++
        log(args, 'synth', `${seg.id} ❌ ${e.message || e}`)
        files.push({ id: seg.id, output, error: String(e.message || e) })
      }
    }
    const summary = {
      ok: failed === 0,
      mode: 'segments',
      out_dir: path.resolve(outDir),
      total: targets.length,
      synthesized: files.filter((f) => !f.skipped && !f.error).length,
      skipped,
      failed,
      files,
    }
    if (args.json) console.log(JSON.stringify(summary, null, 2))
    else log(args, 'synth', `完成：合成 ${summary.synthesized} / 跳过 ${skipped} / 失败 ${failed}`)
    return failed ? 1 : 0
  }

  const text = args.text
  const output = args.output
  if (!text) throw new Error('缺少 --text；批量合成请用 --segments 与 --out-dir')
  if (!output) throw new Error('单条合成需要 --output out.wav')
  const engine = await makeEngine(args)
  const result = engine.synth(text, { voice: globalVoice, speed: globalSpeed, pitch: globalPitch })
  writeWav16(output, result.audio, result.sampleRate)
  const duration = result.audio.length / result.sampleRate
  const summary = {
    ok: true,
    mode: 'single',
    output: path.resolve(output),
    voice: globalVoice,
    speed: globalSpeed,
    pitch: globalPitch,
    duration: Number(duration.toFixed(3)),
    chars: countChars(text),
    sentences: result.sentences,
    synthesis_ms: result.synthesisMs,
  }
  if (args.json) console.log(JSON.stringify(summary, null, 2))
  else {
    log(
      args,
      'synth',
      `✅ ${path.resolve(output)} · ${duration.toFixed(2)}s · ${voiceLabel(globalVoice)} · 合成 ${result.synthesisMs}ms（${result.sentences} 句）`,
    )
  }
  return 0
}

function cmdCheck(args) {
  if (!args.segments) throw new Error('check 需要 --segments')
  if (!args['audio-dir']) throw new Error('check 需要 --audio-dir')
  const rateLo = toNumber(args['rate-lo'], DEFAULT_RATE_LO, '--rate-lo')
  const rateHi = toNumber(args['rate-hi'], DEFAULT_RATE_HI, '--rate-hi')
  const segments = loadSegments(args.segments)
  const audioDir = args['audio-dir']
  const rows = []
  for (const s of segments) {
    const wav = path.join(audioDir, `${s.id}.wav`)
    const chars = countChars(s.text)
    if (!fs.existsSync(wav)) {
      rows.push({ seg: s.id, chars, dur: null, rate: null, flag: 'MISSING' })
      continue
    }
    let dur = null
    try {
      dur = wavInfo(wav).duration
    } catch {
      rows.push({ seg: s.id, chars, dur: null, rate: null, flag: 'INVALID' })
      continue
    }
    const rate = dur > 0 ? chars / dur : null
    const r = rate === null ? null : Number(rate.toFixed(2))
    const flag = r === null ? 'INVALID' : r < rateLo ? 'SLOW' : r > rateHi ? 'FAST' : 'OK'
    rows.push({ seg: s.id, chars, dur: Number(dur.toFixed(2)), rate: r, flag })
  }
  const bad = rows.filter((r) => r.flag !== 'OK')
  const validRates = rows.map((r) => r.rate).filter((r) => typeof r === 'number')
  const avg = validRates.length
    ? Number((validRates.reduce((a, b) => a + b, 0) / validRates.length).toFixed(2))
    : 0
  if (args.json) {
    console.log(JSON.stringify({ avg_rate: avg, bad, rows }, null, 2))
  } else {
    log(args, 'check', `语速校验 ｜ 正常 ${rateLo}–${rateHi} 字/秒 ｜ 共 ${rows.length} 段 ｜ 均速 ${avg} ｜ 异常 ${bad.length}`)
    for (const r of rows) {
      if (r.flag === 'OK' && !args['slow-only']) continue
      const rateTxt = r.rate === null ? '—' : `${r.rate} 字/秒`
      console.log(`  ${r.flag.padEnd(7)} ${r.seg}  ${r.chars} 字 / ${r.dur ?? '—'}s = ${rateTxt}`)
    }
    if (bad.length) log(args, 'check', '→ 可调整 --speed（如 0.85 / 1.0 / 1.15）后对异常段加 --force 重新合成')
  }
  return bad.length ? 1 : 0
}

function cmdMix(args) {
  if (!args.segments) throw new Error('mix 需要 --segments')
  if (!args['audio-dir']) throw new Error('mix 需要 --audio-dir')
  if (!args.out) throw new Error('mix 需要 --out final.wav')
  const segments = loadSegments(args.segments)
  const audioDir = args['audio-dir']
  const items = []
  for (const s of segments) {
    const wav = path.join(audioDir, `${s.id}.wav`)
    if (!fs.existsSync(wav)) {
      log(args, 'mix', `⚠️ 缺少 ${wav}，跳过`)
      continue
    }
    items.push({ path: wav, pause: s.pause_after_sec })
  }
  if (!items.length) throw new Error('没有可拼接的 wav')
  const info = mixWavs(items, args.out)
  log(
    args,
    'mix',
    `拼接完成：${items.length} 段 → ${path.resolve(args.out)}（${info.duration.toFixed(2)}s，${info.sampleRate}Hz）`,
  )
  if (args.loudnorm !== undefined && args.loudnorm !== true) {
    const loudnorm = toNumber(args.loudnorm, -14, '--loudnorm')
    const tp = toNumber(args.tp, -1.0, '--tp')
    const ffmpeg = process.env.FFMPEG || 'ffmpeg'
    const abs = path.resolve(args.out)
    const norm = `${abs}.norm.wav`
    const res = spawnSync(
      ffmpeg,
      [
        '-y',
        '-v',
        'error',
        '-i',
        abs,
        '-af',
        `loudnorm=I=${loudnorm}:TP=${tp}:LRA=11`,
        '-ar',
        String(info.sampleRate),
        '-ac',
        String(info.channels),
        '-c:a',
        'pcm_s16le',
        norm,
      ],
      { encoding: 'utf8' },
    )
    if (res.error || res.status !== 0) {
      throw new Error(`loudnorm 失败：${res.error?.message || res.stderr?.trim() || 'ffmpeg 不可用'}`)
    }
    fs.renameSync(norm, abs)
    log(args, 'mix', `loudnorm 完成：I=${loudnorm} LUFS / TP=${tp} dBFS`)
  }
  return 0
}

async function main() {
  const args = parseArgv(process.argv.slice(2))
  const cmd = args._[0] || (args.help ? 'help' : '')
  if (!cmd || cmd === 'help' || args.help) {
    console.log(usage())
    return 0
  }
  switch (cmd) {
    case 'voices':
      return cmdVoices(args)
    case 'synth':
      return await cmdSynth(args)
    case 'check':
      return cmdCheck(args)
    case 'mix':
      return cmdMix(args)
    default:
      throw new Error(`未知子命令 ${cmd}，可用：voices / synth / check / mix / help`)
  }
}

main()
  .then((code) => {
    process.exitCode = code
  })
  .catch((err) => {
    console.error(`[mili-tts] ❌ ${err?.message || err}`)
    process.exitCode = 1
  })
