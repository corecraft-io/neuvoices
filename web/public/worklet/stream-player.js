// 流式 PCM 播放 AudioWorklet：维护队列按顺序连续播放，并把已播放采样数上报给主线程。
// 每块数据是 24kHz（或已重采样到 AudioContext 采样率）的单声道 Float32Array。
class StreamPlayerProcessor extends AudioWorkletProcessor {
  constructor() {
    super()
    this.queue = []
    this.current = null
    this.offset = 0
    this.played = 0
    this.blocks = 0
    this.port.onmessage = (event) => {
      const data = event.data
      if (!data || !data.type) return
      if (data.type === 'chunk') {
        if (data.samples && data.samples.length > 0) {
          this.queue.push(data.samples)
        }
      } else if (data.type === 'clear') {
        this.queue = []
        this.current = null
        this.offset = 0
        this.played = 0
        this.blocks = 0
        this.port.postMessage({ type: 'tick', played: 0, buffered: 0 })
      }
    }
  }

  bufferedSamples() {
    let n = 0
    for (let i = 0; i < this.queue.length; i++) n += this.queue[i].length
    if (this.current) n += this.current.length - this.offset
    return n
  }

  process(inputs, outputs) {
    const out = outputs[0] && outputs[0][0]
    if (!out) return true
    let written = 0
    while (written < out.length) {
      if (!this.current) {
        if (this.queue.length === 0) break
        this.current = this.queue.shift()
        this.offset = 0
        if (!this.current || this.current.length === 0) {
          this.current = null
          continue
        }
      }
      const available = this.current.length - this.offset
      const n = Math.min(available, out.length - written)
      out.set(this.current.subarray(this.offset, this.offset + n), written)
      this.offset += n
      written += n
      this.played += n
      if (this.offset >= this.current.length) {
        this.current = null
      }
    }
    // 约每 43ms 上报一次（128 帧 * 8 块）
    this.blocks = (this.blocks + 1) % 8
    if (this.blocks === 0) {
      this.port.postMessage({ type: 'tick', played: this.played, buffered: this.bufferedSamples() })
    }
    return true
  }
}

registerProcessor('stream-player', StreamPlayerProcessor)
