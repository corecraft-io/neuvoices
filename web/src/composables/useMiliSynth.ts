// mili-tts 浏览器本地合成：通过 Web Worker + WASM 运行，音频复用同一套 WebAudio 播放/下载。
import { computed, ref, shallowRef } from 'vue'
import { STREAM_SAMPLE_RATE, StreamPlayer, encodeWav16 } from '../audio/player'
import type { SynthPhase, SynthRecord } from './useStreamSynth'

export interface MiliStartParams {
  text: string
  voice: string
  voiceLabel?: string
  language?: string
  speed?: number
  pitch?: number
}

type MiliWorkerMsg =
  | { type: 'progress'; done: number }
  | { type: 'ready'; voices: string[]; sampleRate: number; hop: number }
  | { type: 'fetch'; id: number; done: number }
  | { type: 'read'; id: number; sentences: unknown[] }
  | { type: 'audio'; id: number; index: number; audio: Float32Array; took: number; effectiveSpeed: number }
  | { type: 'done'; id: number }
  | { type: 'error'; id: number; message: string }

const MAX_RECORDS = 20
const MILI_VOICE_INDEX: Record<string, number> = { suqing: 0, linxi: 1, luchuan: 2 }

function newId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID()
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

export function useMiliSynth() {
  const player = shallowRef<StreamPlayer | null>(null)
  const phase = ref<SynthPhase>('idle')
  const errorCode = ref('')
  const errorMessage = ref('')
  const current = ref<SynthRecord | null>(null)
  const records = ref<SynthRecord[]>([])
  const playedSeconds = ref(0)
  const generatedSeconds = ref(0)
  const playing = ref(false)
  const ttfcMs = ref<number | null>(null)
  const loadingProgress = ref<number | null>(null)
  const modelReady = ref(false)

  let worker: Worker | null = null
  let workerReady = false
  let sampleRate = STREAM_SAMPLE_RATE
  let requestSeq = 0
  let activeRequestId: number | null = null
  let startedAt = 0
  let firstAudioAt: number | null = null

  const busy = computed(
    () =>
      phase.value === 'connecting' ||
      phase.value === 'queued' ||
      phase.value === 'waiting_first_audio' ||
      phase.value === 'streaming',
  )

  function ensurePlayer(): StreamPlayer {
    if (!player.value) {
      const p = new StreamPlayer()
      p.onTick = (played) => {
        const rate = p.outputSampleRate
        playedSeconds.value = played / rate
        const rec = current.value
        if (
          playing.value &&
          rec &&
          rec.finalized &&
          rec.durationSeconds > 0 &&
          playedSeconds.value >= rec.durationSeconds - 0.02
        ) {
          playedSeconds.value = rec.durationSeconds
          playing.value = false
        }
      }
      player.value = p
    }
    return player.value
  }

  function pushRecord(rec: SynthRecord) {
    rec.finalized = true
    records.value = [rec, ...records.value.filter((r) => r.id !== rec.id)].slice(0, MAX_RECORDS)
  }

  function stopPlayback() {
    playing.value = false
    player.value?.clear()
  }

  function resetWorker() {
    const w = worker
    worker = null
    workerReady = false
    modelReady.value = false
    try {
      w?.terminate()
    } catch {
      // ignore
    }
  }

  function onAudio(msg: Extract<MiliWorkerMsg, { type: 'audio' }>) {
    const rec = current.value
    if (!rec || msg.id !== activeRequestId) return
    const chunk = msg.audio
    if (!chunk || !chunk.length) return
    if (firstAudioAt === null) {
      firstAudioAt = performance.now()
      ttfcMs.value = Math.round(firstAudioAt - startedAt)
      rec.ttfcMs = ttfcMs.value
      phase.value = 'streaming'
      loadingProgress.value = null
    }
    rec.chunks.push(chunk)
    rec.durationSeconds += chunk.length / sampleRate
    generatedSeconds.value = rec.durationSeconds
    playing.value = true
    try {
      ensurePlayer().pushChunk(chunk)
    } catch (e) {
      console.warn('音频块入队失败:', e)
    }
  }

  function onDone(msg: Extract<MiliWorkerMsg, { type: 'done' }>) {
    if (msg.id !== activeRequestId) return
    activeRequestId = null
    const rec = current.value
    if (!rec) return
    rec.finalized = true
    phase.value = 'done'
    generatedSeconds.value = rec.durationSeconds
    pushRecord(rec)
  }

  function onError(msg: Extract<MiliWorkerMsg, { type: 'error' }>) {
    if (msg.id === 0) {
      // 模型/运行时加载失败
      const rec = current.value
      activeRequestId = null
      loadingProgress.value = null
      resetWorker()
      errorCode.value = 'MILI_LOAD_FAILED'
      errorMessage.value = `mili-tts 加载失败：${msg.message}`
      if (rec) {
        rec.finalized = true
        if (rec.chunks.length > 0) pushRecord(rec)
        else if (current.value?.id === rec.id) current.value = null
      }
      stopPlayback()
      playedSeconds.value = 0
      phase.value = 'error'
      return
    }
    if (msg.id !== activeRequestId) return
    activeRequestId = null
    const rec = current.value
    errorCode.value = 'MILI_SYNTH_FAILED'
    errorMessage.value = `mili-tts 合成失败：${msg.message}`
    if (rec) {
      rec.finalized = true
      if (rec.chunks.length > 0) pushRecord(rec)
      else if (current.value?.id === rec.id) current.value = null
    }
    stopPlayback()
    playedSeconds.value = 0
    phase.value = 'error'
  }

  function onWorkerMessage(msg: MiliWorkerMsg) {
    switch (msg.type) {
      case 'progress':
        loadingProgress.value = Math.max(0, Math.min(1, msg.done))
        break
      case 'ready':
        workerReady = true
        modelReady.value = true
        loadingProgress.value = null
        sampleRate = msg.sampleRate || STREAM_SAMPLE_RATE
        if (activeRequestId !== null && phase.value === 'connecting') {
          phase.value = 'waiting_first_audio'
        }
        break
      case 'fetch':
        if (msg.id === activeRequestId) loadingProgress.value = Math.max(0, Math.min(1, msg.done))
        break
      case 'read':
        break
      case 'audio':
        onAudio(msg)
        break
      case 'done':
        onDone(msg)
        break
      case 'error':
        onError(msg)
        break
    }
  }

  function ensureWorker(): Worker | null {
    if (worker) return worker
    if (typeof Worker === 'undefined') {
      errorCode.value = 'MILI_UNSUPPORTED'
      errorMessage.value = '当前浏览器不支持 Web Worker，无法运行 mili-tts'
      phase.value = 'error'
      return null
    }
    try {
      const w = new Worker('/mili/worker.js', { type: 'module' })
      w.onmessage = (ev: MessageEvent<MiliWorkerMsg>) => {
        if (worker === w) onWorkerMessage(ev.data)
      }
      w.onerror = (ev) => {
        if (worker !== w) return
        const rec = current.value
        activeRequestId = null
        loadingProgress.value = null
        resetWorker()
        errorCode.value = 'MILI_LOAD_FAILED'
        errorMessage.value = `mili-tts 加载失败：${ev.message || '运行时出错'}`
        if (rec) {
          rec.finalized = true
          if (rec.chunks.length > 0) pushRecord(rec)
          else if (current.value?.id === rec.id) current.value = null
        }
        stopPlayback()
        phase.value = 'error'
      }
      worker = w
      workerReady = false
      modelReady.value = false
      loadingProgress.value = 0
      return w
    } catch (e) {
      errorCode.value = 'MILI_UNSUPPORTED'
      errorMessage.value = `mili-tts 初始化失败：${e instanceof Error ? e.message : String(e)}`
      phase.value = 'error'
      return null
    }
  }

  function preload() {
    if (worker || workerReady) return
    ensureWorker()
  }

  async function start(params: MiliStartParams) {
    const text = params.text.trim()
    if (!text) {
      errorCode.value = 'INVALID_ARGUMENT'
      errorMessage.value = '请输入要合成的文本'
      phase.value = 'error'
      return
    }
    stopPlayback()
    errorCode.value = ''
    errorMessage.value = ''
    ttfcMs.value = null
    firstAudioAt = null
    startedAt = performance.now()
    playedSeconds.value = 0
    generatedSeconds.value = 0

    const rec: SynthRecord = {
      id: newId(),
      engine: 'mili',
      text,
      voice: params.voiceLabel || params.voice,
      language: params.language || 'zh',
      chunks: [],
      words: [],
      durationSeconds: 0,
      cutShort: false,
      createdAt: Date.now(),
      cancelled: false,
      ttfcMs: null,
      finalized: false,
    }
    current.value = rec
    phase.value = 'connecting'

    const p = ensurePlayer()
    try {
      await p.prepare()
    } catch (e) {
      console.warn('AudioWorklet 初始化失败，将静默生成:', e)
    }
    if (current.value?.id !== rec.id || rec.cancelled) return

    const w = ensureWorker()
    if (!w) return
    const id = ++requestSeq
    activeRequestId = id
    if (workerReady) phase.value = 'waiting_first_audio'
    try {
      w.postMessage({
        type: 'speak',
        id,
        text,
        voice: MILI_VOICE_INDEX[params.voice] ?? 0,
        speed: params.speed ?? 1,
        pitch: ((params.pitch ?? 0) * Math.LN2) / 12,
      })
    } catch (e) {
      activeRequestId = null
      errorCode.value = 'MILI_SYNTH_FAILED'
      errorMessage.value = `无法启动 mili-tts 合成：${e instanceof Error ? e.message : String(e)}`
      rec.finalized = true
      if (current.value?.id === rec.id) current.value = null
      phase.value = 'error'
    }
  }

  function cancel() {
    if (worker && activeRequestId !== null) {
      try {
        worker.postMessage({ type: 'stop' })
      } catch {
        // ignore
      }
    }
    activeRequestId = null
    const rec = current.value
    if (rec) {
      rec.cancelled = true
      rec.finalized = true
      if (rec.chunks.length > 0) pushRecord(rec)
      else if (current.value?.id === rec.id) current.value = null
    }
    stopPlayback()
    playedSeconds.value = 0
    loadingProgress.value = null
    phase.value = 'cancelled'
  }

  async function replay(record: SynthRecord) {
    if (busy.value || record.chunks.length === 0) return
    stopPlayback()
    current.value = record
    errorCode.value = ''
    errorMessage.value = ''
    ttfcMs.value = record.ttfcMs
    generatedSeconds.value = record.durationSeconds
    playedSeconds.value = 0
    phase.value = 'done'

    const p = ensurePlayer()
    try {
      await p.prepare()
      p.clear()
      for (const chunk of record.chunks) {
        p.pushChunk(chunk)
      }
      playing.value = true
    } catch (e) {
      console.warn('重播失败:', e)
      errorCode.value = 'AUDIO_UNAVAILABLE'
      errorMessage.value = '浏览器不支持音频播放，无法重播'
      phase.value = 'error'
    }
  }

  function download(record: SynthRecord | null) {
    if (!record || record.chunks.length === 0) return
    const blob = encodeWav16(record.chunks, STREAM_SAMPLE_RATE)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    const stamp = new Date(record.createdAt).toISOString().replace(/[:.]/g, '-').slice(0, 19)
    a.href = url
    a.download = `neuvoices_mili_${record.voice || 'default'}_${stamp}.wav`
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  async function dispose() {
    resetWorker()
    stopPlayback()
    loadingProgress.value = null
    if (player.value) {
      await player.value.dispose()
      player.value = null
    }
  }

  return {
    phase,
    busy,
    playing,
    errorCode,
    errorMessage,
    current,
    records,
    playedSeconds,
    generatedSeconds,
    ttfcMs,
    loadingProgress,
    modelReady,
    preload,
    start,
    cancel,
    replay,
    download,
    stopPlayback,
    dispose,
  }
}
