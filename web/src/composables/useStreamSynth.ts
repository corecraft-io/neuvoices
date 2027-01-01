// 流式合成状态机 + WebSocket 协议 + WebAudio 播放/重播/下载。
// 状态机：idle → connecting → waiting_first_audio → streaming → done | cancelled | error
import { computed, ref, shallowRef } from 'vue'
import type { Word } from '../gen/neuvoices/v1/common'
import { WsClientMessage, WsServerMessage } from '../gen/neuvoices/v1/synthesis'
import { STREAM_SAMPLE_RATE, StreamPlayer, encodeWav16, pcmBytesToFloat32 } from '../audio/player'

export type SynthPhase =
  | 'idle'
  | 'connecting'
  | 'queued'
  | 'waiting_first_audio'
  | 'streaming'
  | 'done'
  | 'cancelled'
  | 'error'

export interface SynthRecord {
  id: string
  engine: 'neutts' | 'mili'
  text: string
  voice: string
  language: string
  chunks: Float32Array[]
  words: Word[]
  durationSeconds: number
  cutShort: boolean
  createdAt: number
  cancelled: boolean
  ttfcMs: number | null
  finalized: boolean
}

export interface StartParams {
  text: string
  voice?: string
  language: string
  seed?: number | null
}

const MAX_RECORDS = 20

function newId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID()
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

export function useStreamSynth() {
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

  let ws: WebSocket | null = null
  let startedAt = 0
  let firstAudioAt: number | null = null

  const busy = computed(
    () =>
      phase.value === 'connecting' ||
      phase.value === 'queued' ||
      phase.value === 'waiting_first_audio' ||
      phase.value === 'streaming',
  )

  const words = computed<Word[]>(() => current.value?.words ?? [])

  // 播放时钟驱动词级高亮：played ∈ [start, end)
  const activeWordIndex = computed(() => {
    const t = playedSeconds.value
    const list = words.value
    for (let i = 0; i < list.length; i++) {
      if (t >= list[i].start && t < list[i].end) return i
    }
    return -1
  })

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

  function detachSocket() {
    const sock = ws
    ws = null
    if (sock) {
      sock.onopen = null
      sock.onmessage = null
      sock.onerror = null
      sock.onclose = null
      try {
        sock.close()
      } catch {
        // ignore
      }
    }
  }

  function stopPlayback() {
    playing.value = false
    player.value?.clear()
  }

  function handleServerError(rec: SynthRecord, code: string, message: string) {
    errorCode.value = code
    errorMessage.value = message
    rec.finalized = true
    detachSocket()
    stopPlayback()
    playedSeconds.value = 0
    if (rec.chunks.length > 0) {
      pushRecord(rec)
    } else if (current.value?.id === rec.id) {
      current.value = null
    }
    phase.value = 'error'
  }

  async function start(params: StartParams) {
    const text = params.text.trim()
    if (!text) {
      errorCode.value = 'INVALID_ARGUMENT'
      errorMessage.value = '请输入要合成的文本'
      phase.value = 'error'
      return
    }
    detachSocket()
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
      engine: 'neutts',
      text,
      voice: params.voice ?? '',
      language: params.language,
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

    let p: StreamPlayer
    try {
      p = ensurePlayer()
      await p.prepare()
    } catch (e) {
      // 音频播放不可用时不阻塞生成：仍可生成并下载 WAV
      console.warn('AudioWorklet 初始化失败，将静默生成:', e)
      p = ensurePlayer()
    }

    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
    let socket: WebSocket
    try {
      socket = new WebSocket(`${scheme}//${location.host}/api/v1/ws/synthesize`)
    } catch {
      errorCode.value = 'WS_CONNECT_FAILED'
      errorMessage.value = '无法创建 WebSocket 连接'
      phase.value = 'error'
      return
    }
    socket.binaryType = 'arraybuffer'
    ws = socket

    socket.onopen = () => {
      if (ws !== socket) return
      phase.value = 'waiting_first_audio'
      const seed =
        params.seed !== undefined && params.seed !== null && !Number.isNaN(params.seed)
          ? String(params.seed)
          : undefined
      const bytes = WsClientMessage.encode({
        start: { text, voice: params.voice ?? '', language: params.language, seed },
        cancel: undefined,
      }).finish()
      try {
        socket.send(bytes)
      } catch {
        // onclose 会处理
      }
    }

    socket.onmessage = (ev) => {
      if (ws !== socket) return
      if (!(ev.data instanceof ArrayBuffer)) return
      let msg: WsServerMessage
      try {
        msg = WsServerMessage.decode(new Uint8Array(ev.data))
      } catch {
        return
      }
      if (msg.started) {
        phase.value = 'waiting_first_audio'
        return
      }
      if (msg.words) {
        rec.words.push(...msg.words.words)
        return
      }
      if (msg.audio) {
        const chunk = pcmBytesToFloat32(msg.audio.pcmF32le)
        if (!chunk.length) return
        if (firstAudioAt === null) {
          firstAudioAt = performance.now()
          ttfcMs.value = Math.round(firstAudioAt - startedAt)
          rec.ttfcMs = ttfcMs.value
          phase.value = 'streaming'
        }
        rec.chunks.push(chunk)
        rec.durationSeconds += chunk.length / STREAM_SAMPLE_RATE
        generatedSeconds.value = rec.durationSeconds
        playing.value = true
        try {
          p.pushChunk(chunk)
        } catch (e) {
          console.warn('音频块入队失败:', e)
        }
        return
      }
      if (msg.done) {
        rec.durationSeconds = msg.done.durationSeconds || rec.durationSeconds
        rec.cutShort = msg.done.cutShort
        rec.finalized = true
        phase.value = 'done'
        generatedSeconds.value = rec.durationSeconds
        pushRecord(rec)
        detachSocket()
        return
      }
      if (msg.error) {
        handleServerError(rec, msg.error.code, msg.error.message)
      }
    }

    socket.onerror = () => {
      // onclose 统一处理
    }

    socket.onclose = () => {
      if (ws !== socket) return
      ws = null
      if (phase.value === 'connecting' || phase.value === 'waiting_first_audio') {
        rec.finalized = true
        errorCode.value = 'WS_CONNECT_FAILED'
        errorMessage.value = '无法连接合成服务：请确认已登录且后端服务已启动'
        phase.value = 'error'
      } else if (phase.value === 'streaming' && !rec.finalized) {
        rec.finalized = true
        errorCode.value = 'CONNECTION_LOST'
        errorMessage.value = '连接中断，已生成的部分音频可回放'
        if (rec.chunks.length > 0) pushRecord(rec)
        phase.value = 'error'
      }
    }
  }

  function cancel() {
    const sock = ws
    if (sock) {
      try {
        if (sock.readyState === WebSocket.OPEN) {
          sock.send(WsClientMessage.encode({ start: undefined, cancel: {} }).finish())
        }
      } catch {
        // ignore
      }
    }
    detachSocket()
    const rec = current.value
    if (rec) {
      rec.cancelled = true
      rec.finalized = true
      if (rec.chunks.length > 0) {
        pushRecord(rec)
      } else {
        current.value = null
      }
    }
    stopPlayback()
    playedSeconds.value = 0
    phase.value = 'cancelled'
  }

  async function replay(record: SynthRecord) {
    if (busy.value || record.chunks.length === 0) return
    detachSocket()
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
    a.download = `neuvoices_${record.voice || 'default'}_${stamp}.wav`
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  async function dispose() {
    detachSocket()
    stopPlayback()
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
    words,
    activeWordIndex,
    playedSeconds,
    generatedSeconds,
    ttfcMs,
    start,
    cancel,
    replay,
    download,
    stopPlayback,
    dispose,
  }
}
