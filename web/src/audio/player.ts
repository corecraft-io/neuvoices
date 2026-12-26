// Web Audio 流式播放器：AudioWorklet 环形队列，支持边收边播、立即清空与播放位置回调。
const WORKLET_URL = '/worklet/stream-player.js'

export const STREAM_SAMPLE_RATE = 24000

export class StreamPlayer {
  private ctx: AudioContext | null = null
  private node: AudioWorkletNode | null = null
  private initPromise: Promise<void> | null = null
  onTick: ((playedSamples: number, bufferedSamples: number) => void) | null = null

  /** 当前 AudioContext 的输出采样率（通常为 24kHz 或 48kHz）。 */
  get outputSampleRate(): number {
    return this.ctx?.sampleRate ?? STREAM_SAMPLE_RATE
  }

  /** 在用户手势里调用，确保 AudioContext 可播放。 */
  async prepare(): Promise<void> {
    if (!this.initPromise) {
      this.initPromise = this.init()
    }
    await this.initPromise
    if (this.ctx && this.ctx.state === 'suspended') {
      try {
        await this.ctx.resume()
      } catch {
        // 忽略：浏览器策略限制时首次交互后会恢复
      }
    }
  }

  private async init(): Promise<void> {
    let ctx: AudioContext
    try {
      ctx = new AudioContext({ sampleRate: STREAM_SAMPLE_RATE })
    } catch {
      ctx = new AudioContext()
    }
    await ctx.audioWorklet.addModule(WORKLET_URL)
    const node = new AudioWorkletNode(ctx, 'stream-player', {
      numberOfInputs: 0,
      numberOfOutputs: 1,
      outputChannelCount: [1],
    })
    node.connect(ctx.destination)
    node.port.onmessage = (event: MessageEvent) => {
      const data = event.data
      if (data && data.type === 'tick') {
        this.onTick?.(data.played ?? 0, data.buffered ?? 0)
      }
    }
    this.ctx = ctx
    this.node = node
  }

  pushChunk(chunk: Float32Array): void {
    if (!this.ctx || !this.node || chunk.length === 0) return
    let data: Float32Array
    if (this.ctx.sampleRate !== STREAM_SAMPLE_RATE) {
      data = resample(chunk, STREAM_SAMPLE_RATE, this.ctx.sampleRate)
    } else {
      // 复制一份：transfer 会 detach 原数组，而记录里还要保留原始 PCM 供重播/下载
      data = new Float32Array(chunk)
    }
    this.node.port.postMessage({ type: 'chunk', samples: data }, [data.buffer])
  }

  clear(): void {
    this.node?.port.postMessage({ type: 'clear' })
  }

  async dispose(): Promise<void> {
    try {
      this.node?.disconnect()
    } catch {
      // ignore
    }
    try {
      await this.ctx?.close()
    } catch {
      // ignore
    }
    this.ctx = null
    this.node = null
    this.initPromise = null
  }
}

/** 线性插值重采样（仅当浏览器 AudioContext 采样率不是 24kHz 时使用）。 */
export function resample(input: Float32Array, from: number, to: number): Float32Array {
  const ratio = to / from
  const outLen = Math.max(1, Math.round(input.length * ratio))
  const out = new Float32Array(outLen)
  for (let i = 0; i < outLen; i++) {
    const src = i / ratio
    const i0 = Math.floor(src)
    const i1 = Math.min(i0 + 1, input.length - 1)
    const frac = src - i0
    out[i] = input[i0] * (1 - frac) + input[i1] * frac
  }
  return out
}

/** 把 float32 PCM 块编码成 16-bit 单声道 WAV Blob。 */
export function encodeWav16(chunks: Float32Array[], sampleRate = STREAM_SAMPLE_RATE): Blob {
  const total = chunks.reduce((n, c) => n + c.length, 0)
  const buffer = new ArrayBuffer(44 + total * 2)
  const view = new DataView(buffer)
  const writeStr = (offset: number, s: string) => {
    for (let i = 0; i < s.length; i++) view.setUint8(offset + i, s.charCodeAt(i))
  }
  writeStr(0, 'RIFF')
  view.setUint32(4, 36 + total * 2, true)
  writeStr(8, 'WAVE')
  writeStr(12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, sampleRate, true)
  view.setUint32(28, sampleRate * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  writeStr(36, 'data')
  view.setUint32(40, total * 2, true)
  let offset = 44
  for (const chunk of chunks) {
    for (let i = 0; i < chunk.length; i++) {
      const s = Math.max(-1, Math.min(1, chunk[i]))
      view.setInt16(offset, Math.round(s * 32767), true)
      offset += 2
    }
  }
  return new Blob([buffer], { type: 'audio/wav' })
}

/** 把服务端 AudioChunk.pcmF32le 字节解析为 Float32Array。 */
export function pcmBytesToFloat32(bytes: Uint8Array): Float32Array {
  const count = Math.floor(bytes.byteLength / 4)
  const out = new Float32Array(count)
  if (count === 0) return out
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  for (let i = 0; i < count; i++) {
    out[i] = view.getFloat32(i * 4, true)
  }
  return out
}

/** 解析 WAV 头获取采样率/声道/时长（用于克隆页前端校验与提示）。 */
export interface WavInfo {
  sampleRate: number
  channels: number
  bitsPerSample: number
  durationSeconds: number
  formatTag: number
}

export function parseWavInfo(buffer: ArrayBuffer): WavInfo {
  const view = new DataView(buffer)
  const str = (offset: number) =>
    String.fromCharCode(
      view.getUint8(offset),
      view.getUint8(offset + 1),
      view.getUint8(offset + 2),
      view.getUint8(offset + 3),
    )
  if (buffer.byteLength < 12 || str(0) !== 'RIFF' || str(8) !== 'WAVE') {
    throw new Error('不是有效的 WAV 文件（缺少 RIFF/WAVE 头）')
  }
  let pos = 12
  let formatTag = 0
  let channels = 0
  let sampleRate = 0
  let bitsPerSample = 0
  let dataBytes = 0
  while (pos + 8 <= buffer.byteLength) {
    const id = str(pos)
    const size = view.getUint32(pos + 4, true)
    const body = pos + 8
    if (id === 'fmt ' && size >= 16 && body + 16 <= buffer.byteLength) {
      formatTag = view.getUint16(body, true)
      channels = view.getUint16(body + 2, true)
      sampleRate = view.getUint32(body + 4, true)
      bitsPerSample = view.getUint16(body + 14, true)
      if (formatTag === 0xfffe && size >= 40 && body + 26 <= buffer.byteLength) {
        formatTag = view.getUint16(body + 24, true)
      }
    } else if (id === 'data') {
      dataBytes = Math.min(size, buffer.byteLength - body)
    }
    pos = body + size + (size % 2 === 1 ? 1 : 0)
  }
  if (!channels || !sampleRate) {
    throw new Error('WAV 缺少 fmt 段或声道数无效')
  }
  const bytesPerSecond = sampleRate * channels * (bitsPerSample / 8)
  return {
    sampleRate,
    channels,
    bitsPerSample,
    formatTag,
    durationSeconds: bytesPerSecond > 0 ? dataBytes / bytesPerSecond : 0,
  }
}
