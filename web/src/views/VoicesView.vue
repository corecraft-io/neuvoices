<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NInput, NSelect, useMessage } from 'naive-ui'
import AppHeader from '../components/AppHeader.vue'
import { ApiError, api } from '../api/client'
import { parseWavInfo, type WavInfo } from '../audio/player'
import { LANGUAGE_LABELS, LANGUAGE_OPTIONS, baseLang, langLabel } from '../constants'
import { useStreamSynth } from '../composables/useStreamSynth'
import { useVoicesStore } from '../stores/voices'
import type { Voice } from '../gen/neuvoices/v1/common'

const MAX_WAV_BYTES = 5 * 1024 * 1024
const PREVIEW_TEXT: Record<string, string> = {
  zh: '你好，这是用我的音色合成的一段试听语音。',
  en: 'Hello, this is a preview of my cloned voice.',
  ja: 'こんにちは、これはクローンした声の試聴です。',
  ko: '안녕하세요, 클론한 목소리의 미리듣기입니다.',
  de: 'Hallo, das ist eine Vorschau meiner geklonten Stimme.',
  fr: 'Bonjour, voici un aperçu de ma voix clonée.',
  es: 'Hola, esta es una muestra de mi voz clonada.',
  pt: 'Olá, esta é uma prévia da minha voz clonada.',
  it: 'Ciao, questa è un\'anteprima della mia voce clonata.',
}

const router = useRouter()
const message = useMessage()
const voiceStore = useVoicesStore()

const name = ref('')
const language = ref('en')
const transcript = ref('')
const file = ref<File | null>(null)
const wavInfo = ref<WavInfo | null>(null)
const fileError = ref('')
const dragOver = ref(false)
const submitting = ref(false)
const serverWarnings = ref<string[]>([])
const createdVoice = ref<Voice | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)

const nameError = computed(() => {
  const n = name.value.trim()
  if (!n) return ''
  if (n.length < 2 || n.length > 20) return '音色名需为 2~20 个字符'
  if (!/^[\p{L}\p{N}_-]+$/u.test(n)) return '仅允许字母、数字、中文、下划线和连字符'
  return ''
})

const durationTier = computed<'error' | 'warn' | 'ok' | null>(() => {
  if (!wavInfo.value) return null
  const d = wavInfo.value.durationSeconds
  if (d < 3 || d > 20) return 'error'
  if (d < 5 || d > 8) return 'warn'
  return 'ok'
})

const durationHint = computed(() => {
  if (!wavInfo.value) return ''
  const d = wavInfo.value.durationSeconds
  if (d < 3) return `录音过短（${d.toFixed(1)} 秒）：需至少 3 秒，建议 5~8 秒`
  if (d > 20) return `录音过长（${d.toFixed(1)} 秒）：最多 20 秒，建议 5~8 秒`
  if (d < 5) return `时长 ${d.toFixed(1)} 秒：可用；5~8 秒效果更好`
  if (d > 8) return `时长 ${d.toFixed(1)} 秒：可用；5~8 秒效果最佳且每次合成更快`
  return `时长 ${d.toFixed(2)} 秒：理想区间`
})

const wavMeta = computed(() => {
  if (!wavInfo.value) return ''
  const ch = wavInfo.value.channels === 1 ? '单声道' : `${wavInfo.value.channels} 声道`
  return `${wavInfo.value.sampleRate} Hz · ${wavInfo.value.bitsPerSample}-bit · ${ch}`
})

// 内置音色按语言聚合：中文优先，其余按语言选项顺序；组内按名称排序
const builtinGroups = computed(() => {
  const map = new Map<string, Voice[]>()
  for (const v of voiceStore.builtin) {
    const key = baseLang(v.language || '')
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(v)
  }
  const preferred = ['zh', ...Object.keys(LANGUAGE_LABELS).filter((l) => l !== 'zh')]
  const langs = [
    ...preferred.filter((l) => map.has(l)),
    ...Array.from(map.keys()).filter((l) => !preferred.includes(l)),
  ]
  return langs.map((lang) => {
    const voices = map.get(lang)!.slice().sort((a, b) => a.name.localeCompare(b.name))
    return { lang, label: langLabel(lang), count: voices.length, voices }
  })
})

const canSubmit = computed(
  () =>
    !submitting.value &&
    name.value.trim().length >= 2 &&
    !nameError.value &&
    transcript.value.trim().length > 0 &&
    !!file.value &&
    wavInfo.value !== null &&
    durationTier.value !== 'error',
)

function pickFile() {
  fileInputRef.value?.click()
}

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const f = input.files?.[0]
  if (f) void handleFile(f)
}

function onDrop(e: DragEvent) {
  dragOver.value = false
  const f = e.dataTransfer?.files?.[0]
  if (f) void handleFile(f)
}

async function handleFile(f: File) {
  serverWarnings.value = []
  createdVoice.value = null
  fileError.value = ''
  const isWav = /\.wav$/i.test(f.name) || f.type === 'audio/wav' || f.type === 'audio/x-wav' || f.type === 'audio/wave'
  if (!isWav) {
    file.value = null
    wavInfo.value = null
    fileError.value = '请上传 .wav 文件（建议 16kHz 以上、单声道、5~8 秒）'
    return
  }
  if (f.size > MAX_WAV_BYTES) {
    file.value = null
    wavInfo.value = null
    fileError.value = '文件过大：参考录音上限 5MB'
    return
  }
  try {
    const buf = await f.arrayBuffer()
    const info = parseWavInfo(buf)
    if (info.sampleRate < 8000 || info.sampleRate > 192000) {
      throw new Error(`采样率 ${info.sampleRate} Hz 不受支持（需 8000~192000 Hz）`)
    }
    file.value = f
    wavInfo.value = info
  } catch (e) {
    file.value = null
    wavInfo.value = null
    fileError.value = e instanceof Error ? e.message : '解析 WAV 文件失败'
  }
}

function clearFile() {
  file.value = null
  wavInfo.value = null
  fileError.value = ''
  if (fileInputRef.value) fileInputRef.value.value = ''
}

async function submit() {
  if (!canSubmit.value || !file.value) return
  submitting.value = true
  fileError.value = ''
  serverWarnings.value = []
  createdVoice.value = null
  try {
    const bytes = new Uint8Array(await file.value.arrayBuffer())
    const resp = await api.cloneVoice({
      name: name.value.trim(),
      language: language.value,
      transcript: transcript.value.trim(),
      audioWav: bytes,
    })
    createdVoice.value = resp.voice ?? null
    serverWarnings.value = resp.warnings
    message.success(`音色「${resp.voice?.name ?? name.value.trim()}」已创建，可在右侧列表中使用`)
    name.value = ''
    transcript.value = ''
    clearFile()
    await voiceStore.fetchVoices()
  } catch (e) {
    fileError.value = e instanceof ApiError ? e.message : e instanceof Error ? e.message : '创建音色失败'
    message.error(fileError.value)
  } finally {
    submitting.value = false
  }
}

function useInStudio(v: Voice) {
  router.push({ path: '/studio', query: { voice: v.name, lang: v.language } })
}

// ---------- 试听 ----------
const previewVoice = ref<Voice | null>(null)
const previewText = ref('')
const previewSynth = useStreamSynth()
const {
  phase: pPhase,
  busy: pBusy,
  playing: pPlaying,
  errorMessage: pError,
  current: pCurrent,
  words: pWords,
  activeWordIndex: pActive,
  playedSeconds: pPlayed,
  generatedSeconds: pGen,
  start: startPreviewSynth,
  cancel: cancelPreview,
  dispose: disposePreview,
} = previewSynth

function togglePreview(v: Voice) {
  if (previewVoice.value?.name === v.name) {
    previewVoice.value = null
    cancelPreview()
    return
  }
  cancelPreview()
  previewVoice.value = v
  previewText.value = PREVIEW_TEXT[v.language] ?? PREVIEW_TEXT.en
}

function startPreview() {
  if (!previewVoice.value) return
  if (pBusy.value) {
    cancelPreview()
    return
  }
  const v = previewVoice.value
  startPreviewSynth({
    text: previewText.value.trim() || PREVIEW_TEXT[v.language] || PREVIEW_TEXT.en,
    voice: v.name,
    language: v.language,
  })
}

const pPercent = computed(() => {
  const gen = pGen.value
  if (gen <= 0) return 0
  return Math.min(100, (pPlayed.value / gen) * 100)
})

const pStatus = computed(() => {
  switch (pPhase.value) {
    case 'connecting':
      return '连接中…'
    case 'waiting_first_audio':
      return '等待首块音频…'
    case 'streaming':
      return '正在播放试听'
    case 'done':
      return pPlaying.value ? '正在播放试听' : '试听完成'
    case 'cancelled':
      return '已取消'
    case 'error':
      return '试听失败'
    default:
      return ''
  }
})

function fmtCreated(ts: string) {
  if (!ts) return ''
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString('zh-CN', { hour12: false })
}

onMounted(async () => {
  try {
    if (!voiceStore.loaded) await voiceStore.fetchVoices()
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载音色列表失败')
  }
})

onBeforeUnmount(() => {
  disposePreview()
})
</script>

<template>
  <div class="page">
    <AppHeader />
    <section class="page-hero">
      <div class="container">
        <h1>几秒钟，克隆你的声音</h1>
        <p class="hero-lead">上传 5~8 秒参考录音与逐字文字稿，创建只属于你的音色，立即在工作台中使用。</p>
      </div>
    </section>
    <main class="container voices-grid">
      <!-- 左栏：创建音色 -->
      <section class="panel">
        <div class="panel-title">
          <span>克隆音色</span>
          <span class="muted small">5~8 秒参考录音 + 逐字文字稿</span>
        </div>

        <div class="field-label">
          <span>音色名称</span>
          <span v-if="nameError" class="small" style="color: var(--nv-red)">{{ nameError }}</span>
          <span v-else class="muted small">2~20 字符，不可与内置音色重名</span>
        </div>
        <n-input v-model:value="name" placeholder="例如：我的声音" :disabled="submitting" />

        <div class="field-label" style="margin-top: 14px">
          <span>参考录音语言</span>
          <span class="muted small">决定文字稿的读音规则</span>
        </div>
        <n-select v-model:value="language" :options="LANGUAGE_OPTIONS" :disabled="submitting" />

        <div class="field-label" style="margin-top: 14px">
          <span>参考录音（WAV）</span>
          <span class="muted small">单人、安静环境、首尾无多余静音</span>
        </div>
        <div
          class="dropzone"
          :class="{ dragover: dragOver, 'has-file': !!file }"
          role="button"
          tabindex="0"
          @click="pickFile"
          @keydown.enter.prevent="pickFile"
          @dragover.prevent="dragOver = true"
          @dragleave.prevent="dragOver = false"
          @drop.prevent="onDrop"
        >
          <template v-if="file && wavInfo">
            <div class="dropzone-title">{{ file.name }}</div>
            <div class="muted small">{{ wavMeta }}</div>
            <div
              class="small"
              style="margin-top: 6px; font-weight: 600"
              :style="{
                color:
                  durationTier === 'ok'
                    ? 'var(--nv-green)'
                    : durationTier === 'warn'
                      ? 'var(--nv-amber)'
                      : 'var(--nv-red)',
              }"
            >
              {{ durationHint }}
            </div>
            <div class="muted small" style="margin-top: 4px">点击可更换文件</div>
          </template>
          <template v-else>
            <div class="dropzone-title">点击选择或拖拽 WAV 文件到这里</div>
            <div class="muted small">5~8 秒单人录音最佳 · 16kHz~44.1kHz · 不超过 5MB</div>
          </template>
        </div>
        <input
          ref="fileInputRef"
          type="file"
          accept=".wav,audio/wav,audio/x-wav"
          style="display: none"
          @change="onFileChange"
        />
        <div v-if="file" style="margin-top: 8px">
          <n-button size="tiny" quaternary :disabled="submitting" @click="clearFile">移除文件</n-button>
        </div>
        <n-alert v-if="fileError" type="error" :bordered="false" style="margin-top: 10px">
          {{ fileError }}
        </n-alert>

        <div class="field-label" style="margin-top: 14px">
          <span>参考录音文字稿</span>
          <span class="muted small">必须与录音逐字一致</span>
        </div>
        <n-input
          v-model:value="transcript"
          type="textarea"
          :autosize="{ minRows: 3, maxRows: 6 }"
          placeholder="把录音里说的话完整、逐字写在这里"
          :disabled="submitting"
        />

        <n-alert v-if="serverWarnings.length" type="warning" :bordered="false" style="margin-top: 12px">
          <div style="font-weight: 600; margin-bottom: 4px">录音质量建议</div>
          <ul style="margin: 0; padding-left: 18px">
            <li v-for="(w, i) in serverWarnings" :key="i">{{ w }}</li>
          </ul>
        </n-alert>

        <n-button
          block
          size="large"
          type="primary"
          style="margin-top: 16px"
          :loading="submitting"
          :disabled="!canSubmit"
          @click="submit"
        >
          创建音色
        </n-button>
        <div class="muted small" style="margin-top: 8px; text-align: center">
          创建后即可在工作台用该音色合成，无需再次上传
        </div>
      </section>

      <!-- 右栏：试听 + 我的音色 + 内置音色 -->
      <section>
        <div v-if="previewVoice" class="panel">
          <div class="panel-title">
            <span>试听 · {{ previewVoice.name }}</span>
            <n-button size="tiny" quaternary @click="togglePreview(previewVoice)">关闭</n-button>
          </div>
          <div class="preview-row">
            <n-input
              v-model:value="previewText"
              placeholder="输入试听文本"
              :disabled="pBusy"
              @keydown.enter.prevent="startPreview"
            />
            <n-button
              :type="pBusy ? 'error' : 'primary'"
              style="min-width: 96px"
              @click="startPreview"
            >
              {{ pBusy ? '取消' : '开始试听' }}
            </n-button>
          </div>
          <n-alert v-if="pError" type="error" :bordered="false" style="margin-top: 10px">
            {{ pError }}
          </n-alert>
          <div v-if="pCurrent" style="margin-top: 12px">
            <div class="status-line" style="justify-content: space-between; margin-bottom: 6px">
              <span class="muted small">
                已播放 {{ pPlayed.toFixed(2) }}s / 已生成 {{ pGen.toFixed(2) }}s
              </span>
              <span class="muted small">{{ pStatus }}</span>
            </div>
            <div class="progress-outer">
              <div class="progress-played" :style="{ width: pPercent + '%' }" />
            </div>
            <div v-if="pWords.length" class="word-ticker" style="max-height: 96px; margin-top: 10px">
              <span
                v-for="(w, i) in pWords"
                :key="i"
                class="word-chip"
                :class="{
                  active: i === pActive,
                  done: i !== pActive && w.end <= pPlayed,
                }"
              >
                {{ w.text }}
              </span>
            </div>
          </div>
        </div>

        <div class="panel">
          <div class="panel-title">
            <span>我的音色（{{ voiceStore.cloned.length }}）</span>
            <span class="muted small">仅自己可见</span>
          </div>
          <div v-if="createdVoice" style="margin-bottom: 12px">
            <n-alert type="success" :bordered="false">
              新音色「{{ createdVoice.name }}」已就绪：
              <a href="#" style="color: inherit; text-decoration: underline" @click.prevent="useInStudio(createdVoice)">
                去工作台使用
              </a>
            </n-alert>
          </div>
          <template v-if="voiceStore.cloned.length">
            <div v-for="v in voiceStore.cloned" :key="v.name" class="voice-item">
              <div class="voice-item-head">
                <span class="voice-item-name">{{ v.name }}</span>
                <span class="pill cloned">克隆</span>
                <span class="pill lang">{{ langLabel(v.language) }}</span>
                <span class="muted small" style="margin-left: auto">{{ fmtCreated(v.createdAt) }}</span>
              </div>
              <div class="muted small" style="margin-top: 4px; word-break: break-word">
                文字稿：{{ v.transcript }}
              </div>
              <div class="action-row" style="margin-top: 10px">
                <n-button size="small" type="primary" secondary @click="useInStudio(v)">去工作台使用</n-button>
                <n-button size="small" secondary @click="togglePreview(v)">
                  {{ previewVoice?.name === v.name ? '收起试听' : '试听' }}
                </n-button>
              </div>
            </div>
          </template>
          <div v-else class="empty-state">
            还没有克隆音色：在左侧上传 5~8 秒参考录音与文字稿即可创建。
          </div>
        </div>

        <div class="panel builtin-panel">
          <div class="panel-title">
            <span>内置音色（{{ voiceStore.builtin.length }}）</span>
            <span class="muted small">来自开源数据集，只读</span>
          </div>
          <div class="builtin-groups">
            <div v-for="g in builtinGroups" :key="g.lang" class="builtin-group">
              <div class="builtin-group-head">
                <span class="builtin-group-title">{{ g.label }}</span>
                <span class="builtin-group-count">{{ g.count }}</span>
              </div>
              <div class="builtin-chips">
                <div v-for="v in g.voices" :key="v.name" class="builtin-chip" :title="v.transcript">
                  {{ v.name }}
                </div>
              </div>
            </div>
          </div>
          <div v-if="!voiceStore.loaded" class="muted small" style="margin-top: 8px">音色加载中…</div>
        </div>
      </section>
    </main>
  </div>
</template>
