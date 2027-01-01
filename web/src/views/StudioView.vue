<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NCollapse, NCollapseItem, NInput, NSelect, useMessage } from 'naive-ui'
import AppHeader from '../components/AppHeader.vue'
import { useStreamSynth, type SynthRecord } from '../composables/useStreamSynth'
import { useMiliSynth } from '../composables/useMiliSynth'
import {
  LANGUAGE_LABELS,
  LANGUAGE_OPTIONS,
  MAX_TEXT_CHARS,
  MILI_EXAMPLES,
  MILI_PITCH_OPTIONS,
  MILI_SPEED_OPTIONS,
  MILI_VOICES,
  TEXT_EXAMPLES,
  baseLang,
  langLabel,
  type SynthEngine,
  type TextExample,
} from '../constants'
import { useAuthStore } from '../stores/auth'
import { useVoicesStore } from '../stores/voices'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const auth = useAuthStore()
const voiceStore = useVoicesStore()

const neutts = useStreamSynth()
const mili = useMiliSynth()

const engine = ref<SynthEngine>('neutts')
const miliVoice = ref('suqing')
const miliSpeed = ref(1.0)
const miliPitch = ref(0)

const phase = computed(() => (engine.value === 'mili' ? mili.phase.value : neutts.phase.value))
const busy = computed(() => (engine.value === 'mili' ? mili.busy.value : neutts.busy.value))
const playing = computed(() => (engine.value === 'mili' ? mili.playing.value : neutts.playing.value))
const errorCode = computed(() => (engine.value === 'mili' ? mili.errorCode.value : neutts.errorCode.value))
const errorMessage = computed(() => (engine.value === 'mili' ? mili.errorMessage.value : neutts.errorMessage.value))
const current = computed(() => (engine.value === 'mili' ? mili.current.value : neutts.current.value))
const records = computed<SynthRecord[]>(() =>
  [...neutts.records.value, ...mili.records.value].sort((a, b) => b.createdAt - a.createdAt),
)
const words = computed(() => (engine.value === 'mili' ? [] : neutts.words.value))
const activeWordIndex = computed(() => (engine.value === 'mili' ? -1 : neutts.activeWordIndex.value))
const playedSeconds = computed(() =>
  engine.value === 'mili' ? mili.playedSeconds.value : neutts.playedSeconds.value,
)
const generatedSeconds = computed(() =>
  engine.value === 'mili' ? mili.generatedSeconds.value : neutts.generatedSeconds.value,
)
const ttfcMs = computed(() => (engine.value === 'mili' ? mili.ttfcMs.value : neutts.ttfcMs.value))

const miliLoadingPercent = computed(() =>
  mili.loadingProgress.value === null ? null : Math.round(mili.loadingProgress.value * 100),
)
const miliModelReady = computed(() => mili.modelReady.value)
const miliVoiceLabel = computed(() => MILI_VOICES.find((v) => v.id === miliVoice.value)?.label ?? miliVoice.value)

const text = ref('')
const language = ref('zh')
const voiceName = ref('')
const seedText = ref('')
const tickerRef = ref<HTMLElement | null>(null)

const examples = computed<TextExample[]>(() => (engine.value === 'mili' ? MILI_EXAMPLES : TEXT_EXAMPLES))
const charCount = computed(() => text.value.length)
const overLimit = computed(() => charCount.value > MAX_TEXT_CHARS)
const canSubmit = computed(() => text.value.trim().length > 0 && !overLimit.value)

const langVoices = computed(() =>
  voiceStore.voices.filter((v) => baseLang(v.language) === baseLang(language.value)),
)
const otherVoices = computed(() =>
  voiceStore.voices.filter((v) => baseLang(v.language) !== baseLang(language.value)),
)
const effectiveVoices = computed(() => (langVoices.value.length ? langVoices.value : voiceStore.voices))

function pickDefaultVoice() {
  const list = effectiveVoices.value
  if (!list.length) {
    voiceName.value = ''
    return
  }
  if (list.some((v) => v.name === voiceName.value)) return
  voiceName.value = (list.find((v) => v.kind === 'builtin') ?? list[0]).name
}

function applyPreferredVoice(name: string) {
  if (name && voiceStore.voices.some((v) => v.name === name)) {
    voiceName.value = name
    return
  }
  pickDefaultVoice()
}

function setEngine(next: SynthEngine) {
  if (engine.value === next || busy.value) return
  if (next === 'mili') neutts.stopPlayback()
  else mili.stopPlayback()
  engine.value = next
  localStorage.setItem('nv.lastEngine', next)
  if (next === 'mili') mili.preload()
}

watch(language, () => {
  pickDefaultVoice()
  localStorage.setItem('nv.lastLang', language.value)
})

watch(voiceName, (v) => {
  if (v) localStorage.setItem('nv.lastVoice', v)
})

watch(miliVoice, (v) => {
  if (v) localStorage.setItem('nv.lastMiliVoice', v)
})

onMounted(async () => {
  window.addEventListener('keydown', onWindowKeydown)
  try {
    if (!voiceStore.loaded) {
      await voiceStore.fetchVoices()
    }
  } catch (e) {
    message.error(e instanceof Error ? e.message : '加载音色列表失败')
  }
  const qEngine = typeof route.query.engine === 'string' ? route.query.engine : ''
  const savedEngine = localStorage.getItem('nv.lastEngine') || ''
  if (qEngine === 'mili' || qEngine === 'neutts') engine.value = qEngine
  else if (savedEngine === 'mili' || savedEngine === 'neutts') engine.value = savedEngine
  if (engine.value === 'mili') mili.preload()

  const savedMiliVoice = localStorage.getItem('nv.lastMiliVoice') || ''
  if (MILI_VOICES.some((v) => v.id === savedMiliVoice)) miliVoice.value = savedMiliVoice

  const qLang = typeof route.query.lang === 'string' ? route.query.lang : ''
  const qVoice = typeof route.query.voice === 'string' ? route.query.voice : ''
  if (qLang && LANGUAGE_LABELS[qLang]) {
    language.value = qLang
  } else {
    const savedLang = localStorage.getItem('nv.lastLang') || ''
    if (savedLang && LANGUAGE_LABELS[savedLang]) language.value = savedLang
  }
  applyPreferredVoice(qVoice || localStorage.getItem('nv.lastVoice') || '')
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
  void neutts.dispose()
  void mili.dispose()
})

function onWindowKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && busy.value) {
    if (engine.value === 'mili') mili.cancel()
    else neutts.cancel()
  }
}

watch(errorCode, async (code) => {
  if (code === 'WS_CONNECT_FAILED') {
    await auth.fetchMe()
    if (!auth.user) {
      message.warning('登录已过期，请重新登录')
      router.push({ path: '/login', query: { redirect: route.fullPath } })
    }
  }
})

function generate() {
  if (busy.value) {
    if (engine.value === 'mili') mili.cancel()
    else neutts.cancel()
    return
  }
  if (!canSubmit.value) return
  if (engine.value === 'mili') {
    neutts.stopPlayback()
    void mili.start({
      text: text.value,
      voice: miliVoice.value,
      voiceLabel: miliVoiceLabel.value,
      language: 'zh-en',
      speed: miliSpeed.value,
      pitch: miliPitch.value,
    })
    return
  }
  let seed: number | null = null
  const rawSeed = seedText.value.trim()
  if (rawSeed) {
    if (!/^\d+$/.test(rawSeed) || !Number.isSafeInteger(Number(rawSeed))) {
      message.warning('seed 需为非负整数（留空表示随机）')
      return
    }
    seed = Number(rawSeed)
  }
  mili.stopPlayback()
  neutts.start({ text: text.value, voice: voiceName.value, language: language.value, seed })
}

function onTextareaKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    e.preventDefault()
    generate()
  }
}

function applyExample(ex: TextExample) {
  text.value = ex.text
  if (engine.value === 'neutts') language.value = ex.lang
}

async function replayCurrent() {
  await replayRecord(current.value)
}

async function openRecord(r: SynthRecord) {
  if (!busy.value) await replayRecord(r)
}

async function replayRecord(r: SynthRecord | null) {
  if (!r || busy.value) return
  if (r.engine === 'mili') {
    if (engine.value !== 'mili') setEngine('mili')
    await mili.replay(r)
  } else {
    if (engine.value !== 'neutts') setEngine('neutts')
    await neutts.replay(r)
  }
}

function downloadRecord(r: SynthRecord | null) {
  if (!r) return
  if (r.engine === 'mili') mili.download(r)
  else neutts.download(r)
}

async function copyText() {
  const t = current.value?.text
  if (!t) return
  try {
    await navigator.clipboard.writeText(t)
    message.success('原文已复制')
  } catch {
    message.warning('复制失败，请手动选择文本')
  }
}

const playedPercent = computed(() => {
  const gen = generatedSeconds.value
  if (gen <= 0) return 0
  return Math.min(100, (playedSeconds.value / gen) * 100)
})

const statusText = computed(() => {
  if (
    engine.value === 'mili' &&
    miliLoadingPercent.value !== null &&
    (phase.value === 'idle' || phase.value === 'connecting' || phase.value === 'waiting_first_audio')
  ) {
    return `加载 mili-tts 模型 ${miliLoadingPercent.value}%…`
  }
  switch (phase.value) {
    case 'idle':
      return '等待生成'
    case 'connecting':
      return engine.value === 'mili' ? '准备 mili-tts…' : '连接中…'
    case 'queued':
      return '排队中…'
    case 'waiting_first_audio':
      return engine.value === 'mili' ? '合成中…' : '等待首块音频…'
    case 'streaming':
      return playing.value ? '正在播放' : '生成中…'
    case 'done':
      return playing.value ? '正在播放' : '已完成'
    case 'cancelled':
      return '已取消'
    case 'error':
      return '生成失败'
    default:
      return ''
  }
})

const statusDotClass = computed(() => {
  const p = phase.value
  if (p === 'connecting' || p === 'queued' || p === 'waiting_first_audio' || p === 'streaming') return 'live'
  if (p === 'done') return playing.value ? 'live' : 'ok'
  if (p === 'error') return 'err'
  return ''
})

watch(activeWordIndex, async (idx) => {
  if (idx < 0) return
  await nextTick()
  const el = tickerRef.value?.querySelector<HTMLElement>(`.word-chip[data-idx="${idx}"]`)
  el?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
})

function wordClass(index: number, end: number) {
  if (index === activeWordIndex.value) return 'active'
  if (end <= playedSeconds.value) return 'done'
  return ''
}

function fmtTime(seconds: number) {
  return `${Math.max(0, seconds).toFixed(2)}s`
}

function fmtClock(ts: number) {
  const d = new Date(ts)
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

function recordMeta(r: SynthRecord) {
  const base =
    r.engine === 'mili'
      ? `mili-tts · ${r.voice || '默认'} · ${fmtTime(r.durationSeconds)}`
      : `${langLabel(r.language)} · ${r.voice || '默认'} · ${fmtTime(r.durationSeconds)}`
  const cancelled = r.cancelled ? ' · 已取消' : ''
  const ttfc = r.ttfcMs !== null ? ` · 首${r.engine === 'mili' ? '句' : '块'} ${r.ttfcMs}ms` : ''
  return `${base}${cancelled}${ttfc}`
}
</script>

<template>
  <div class="page">
    <AppHeader />
    <section class="page-hero">
      <div class="container">
        <h1>输入文字，听见自然的声音</h1>
        <p class="hero-lead">
          双引擎本地语音合成：NeuTTS Mini 1 支持 9 种语言、22 个内置音色与克隆音色；mili-tts 支持中文 / 英文与 3 个轻量音色。
        </p>
      </div>
    </section>
    <main class="container studio-grid">
      <!-- 左栏：输入与配置 -->
      <section class="panel">
        <div class="panel-title">
          <span>生成语音</span>
        </div>

        <div class="engine-switch" role="tablist" aria-label="合成引擎">
          <button
            type="button"
            role="tab"
            class="engine-tab"
            :class="{ active: engine === 'neutts' }"
            :aria-selected="engine === 'neutts'"
            :disabled="busy"
            @click="setEngine('neutts')"
          >
            <span class="engine-name">NeuTTS</span>
            <span class="engine-sub">9 种语言 · 22 音色</span>
          </button>
          <button
            type="button"
            role="tab"
            class="engine-tab"
            :class="{ active: engine === 'mili' }"
            :aria-selected="engine === 'mili'"
            :disabled="busy"
            @click="setEngine('mili')"
          >
            <span class="engine-name">mili-tts</span>
            <span class="engine-sub">中文 / 英文 · 3 音色</span>
          </button>
        </div>
        <div v-if="engine === 'mili'" class="mili-note muted small">
          <template v-if="miliLoadingPercent !== null && !miliModelReady">
            mili-tts 模型加载中 {{ miliLoadingPercent }}%…（首次约 12 MB，之后走浏览器缓存）
          </template>
          <template v-else-if="miliModelReady">mili-tts 模型已就绪，全部在浏览器本地合成。</template>
          <template v-else>浏览器本地合成，首次使用会加载约 12 MB 模型。</template>
        </div>

        <div class="field-label">
          <span>文本</span>
          <span class="char-count" :class="{ over: overLimit }">{{ charCount }} / {{ MAX_TEXT_CHARS }}</span>
        </div>
        <n-input
          v-model:value="text"
          type="textarea"
          :autosize="{ minRows: 7, maxRows: 13 }"
          :placeholder="
            engine === 'mili'
              ? '输入要朗读的文字（mili-tts 支持中文、英文与中英混读）…'
              : '输入要朗读的文字（支持中文、英语、日语等 9 种语言）…'
          "
          :disabled="busy"
          @keydown="onTextareaKeydown"
        />
        <div v-if="overLimit" class="small" style="color: var(--nv-red); margin-top: 6px">
          文本过长（上限 {{ MAX_TEXT_CHARS }} 字符<template v-if="engine === 'neutts'">，约 30 秒</template>）：请分段后再生成。
        </div>
        <div style="display: flex; gap: 8px; flex-wrap: wrap; margin-top: 8px">
          <n-button
            v-for="ex in examples"
            :key="ex.label"
            size="tiny"
            secondary
            :disabled="busy"
            @click="applyExample(ex)"
          >
            {{ ex.label }}
          </n-button>
        </div>

        <template v-if="engine === 'neutts'">
          <div class="field-label" style="margin-top: 16px">
            <span>语言</span>
            <span class="muted small">决定读音规则与默认音色</span>
          </div>
          <n-select v-model:value="language" :options="LANGUAGE_OPTIONS" :disabled="busy" />
        </template>
        <template v-else>
          <div class="field-label" style="margin-top: 16px">
            <span>语言</span>
            <span class="muted small">中文 / 英文，自动处理中英混读</span>
          </div>
        </template>

        <div class="field-label" style="margin-top: 16px">
          <span>音色</span>
          <span class="muted small">{{ engine === 'mili' ? miliVoiceLabel : voiceName || '未选择' }}</span>
        </div>

        <template v-if="engine === 'mili'">
          <div class="voice-grid">
            <button
              v-for="v in MILI_VOICES"
              :key="v.id"
              type="button"
              class="voice-card"
              :class="{ selected: v.id === miliVoice }"
              :title="`${v.label} · ${v.desc}`"
              :disabled="busy"
              @click="miliVoice = v.id"
            >
              <div class="voice-card-name">{{ v.label }}</div>
              <div class="voice-card-meta">
                <span class="pill lang">{{ v.gender }}</span>
                <span class="pill cloned">中 / 英</span>
              </div>
            </button>
          </div>
        </template>
        <template v-else>
          <div class="voice-grid">
            <button
              v-for="v in effectiveVoices"
              :key="v.name"
              type="button"
              class="voice-card"
              :class="{ selected: v.name === voiceName }"
              :disabled="busy"
              @click="voiceName = v.name"
            >
              <div class="voice-card-name">{{ v.name }}</div>
              <div class="voice-card-meta">
                <span class="pill lang">{{ langLabel(v.language) }}</span>
                <span v-if="v.kind === 'cloned'" class="pill cloned">克隆</span>
              </div>
            </button>
          </div>
          <div v-if="!voiceStore.loaded" class="muted small" style="margin-top: 8px">音色加载中…</div>

          <div v-if="otherVoices.length" class="other-voices">
            <n-collapse>
              <n-collapse-item title="其他语言音色（效果可能下降）" name="other">
                <div class="voice-grid">
                  <button
                    v-for="v in otherVoices"
                    :key="v.name"
                    type="button"
                    class="voice-card"
                    :class="{ selected: v.name === voiceName }"
                    :disabled="busy"
                    @click="voiceName = v.name"
                  >
                    <div class="voice-card-name">{{ v.name }}</div>
                    <div class="voice-card-meta">
                      <span class="pill lang">{{ langLabel(v.language) }}</span>
                      <span v-if="v.kind === 'cloned'" class="pill cloned">克隆</span>
                    </div>
                  </button>
                </div>
              </n-collapse-item>
            </n-collapse>
          </div>
        </template>

        <n-collapse style="margin-top: 14px">
          <n-collapse-item title="高级选项" name="advanced">
            <template v-if="engine === 'mili'">
              <div class="mili-options">
                <div>
                  <div class="field-label" style="margin-bottom: 6px">
                    <span>语速</span>
                    <span class="muted small">默认 1.0×</span>
                  </div>
                  <n-select v-model:value="miliSpeed" :options="MILI_SPEED_OPTIONS" :disabled="busy" />
                </div>
                <div>
                  <div class="field-label" style="margin-bottom: 6px">
                    <span>音调</span>
                    <span class="muted small">半音</span>
                  </div>
                  <n-select v-model:value="miliPitch" :options="MILI_PITCH_OPTIONS" :disabled="busy" />
                </div>
              </div>
            </template>
            <template v-else>
              <div class="field-label" style="margin-bottom: 6px">
                <span>seed</span>
                <span class="muted small">留空随机；固定数字可复现</span>
              </div>
              <n-input v-model:value="seedText" placeholder="例如 42" :disabled="busy" />
            </template>
          </n-collapse-item>
        </n-collapse>

        <n-button
          block
          size="large"
          style="margin-top: 16px"
          :type="busy ? 'error' : 'primary'"
          :disabled="!busy && !canSubmit"
          @click="generate"
        >
          {{ busy ? '取消生成' : '生成语音' }}
        </n-button>
        <div class="muted small" style="margin-top: 8px; text-align: center">
          ⌘ / Ctrl + Enter 生成 · Esc 取消
        </div>
      </section>

      <!-- 右栏：播放结果 + 会话记录 -->
      <section>
        <div class="panel">
          <div class="panel-title">
            <span>播放与结果</span>
            <span class="status-line">
              <span class="status-dot" :class="statusDotClass" />
              <span>{{ statusText }}</span>
            </span>
          </div>

          <n-alert v-if="errorMessage" type="error" :bordered="false" style="margin-bottom: 12px">
            {{ errorMessage }}
          </n-alert>

          <template v-if="current">
            <div class="status-line" style="margin-bottom: 12px">
              <span class="muted">音色</span>
              <span>{{ current.voice || '默认' }}</span>
              <span class="muted">·</span>
              <span>{{ current.engine === 'mili' ? 'mili-tts · 中文 / 英文' : langLabel(current.language) }}</span>
              <template v-if="ttfcMs !== null">
                <span class="muted">·</span>
                <span>
                  {{ current.engine === 'mili' ? '首句延迟' : '首块延迟' }}
                  <strong class="mono">{{ ttfcMs }} ms</strong>
                </span>
              </template>
              <span class="muted">·</span>
              <span>已生成 <strong class="mono">{{ fmtTime(generatedSeconds) }}</strong></span>
            </div>

            <n-alert v-if="current.cancelled" type="info" :bordered="false" style="margin-bottom: 12px">
              已取消：仅包含前 {{ fmtTime(current.durationSeconds) }} 音频，可重播或下载。
            </n-alert>
            <n-alert v-if="current.cutShort" type="warning" :bordered="false" style="margin-bottom: 12px">
              文本超过 30 秒上限，音频已截断，建议分成多段生成。
            </n-alert>

            <div class="field-label">
              <span>原文</span>
              <span class="muted small">{{ current.text.length }} 字符</span>
            </div>
            <div class="text-preview">{{ current.text }}</div>

            <div class="field-label" style="margin-top: 14px">
              <span>播放进度</span>
              <span class="mono small muted">
                已播放 {{ fmtTime(playedSeconds) }} / 已生成 {{ fmtTime(generatedSeconds) }}
              </span>
            </div>
            <div class="progress-outer" role="progressbar" :aria-valuenow="Math.round(playedPercent)">
              <div class="progress-played" :style="{ width: playedPercent + '%' }" />
            </div>

            <template v-if="current.engine === 'mili'">
              <div class="field-label" style="margin-top: 14px">
                <span>合成方式</span>
                <span class="muted small">mili-tts 在浏览器本地合成</span>
              </div>
              <div class="muted small" style="padding: 6px 2px">
                mili-tts 按句生成音频并自动补句间停顿，不提供词级时间轴。
              </div>
            </template>
            <template v-else>
              <div class="field-label" style="margin-top: 14px">
                <span>词时间轴</span>
                <span class="muted small">显示模型实际读音（数字展开 / 拼音 / 假名），播放时钟驱动高亮</span>
              </div>
              <div v-if="words.length" ref="tickerRef" class="word-ticker">
                <span
                  v-for="(w, i) in words"
                  :key="i"
                  class="word-chip"
                  :class="wordClass(i, w.end)"
                  :data-idx="i"
                  :title="`${w.start.toFixed(2)}s → ${w.end.toFixed(2)}s`"
                >
                  {{ w.text }}
                </span>
              </div>
              <div v-else class="muted small" style="padding: 6px 2px">
                {{ busy ? '等待词时间戳…' : '该记录暂无词时间戳' }}
              </div>
            </template>

            <div class="action-row">
              <n-button
                secondary
                :disabled="!current.chunks.length || busy || playing"
                @click="replayCurrent"
              >
                重播
              </n-button>
              <n-button secondary :disabled="!current.chunks.length" @click="downloadRecord(current)">
                下载 WAV
              </n-button>
              <n-button secondary :disabled="busy || !canSubmit" @click="generate">重新生成</n-button>
              <n-button quaternary @click="copyText">复制原文</n-button>
            </div>
          </template>
          <div v-else class="empty-state">
            <template v-if="engine === 'mili'">
              在左侧输入文本并点击「生成语音」：mili-tts 会在浏览器本地加载模型并合成播放（首次约 12 MB，之后走缓存）。
            </template>
            <template v-else>
              在左侧输入文本并点击「生成语音」：音频会边生成边播放，并实时高亮当前词。
            </template>
          </div>
        </div>

        <div class="panel">
          <div class="panel-title">
            <span>本次会话记录</span>
            <span class="muted small">仅保存在当前页面内存（刷新即清空）</span>
          </div>
          <div v-if="records.length" class="history-list">
            <div
              v-for="r in records"
              :key="r.id"
              class="history-item"
              :class="{ active: current?.id === r.id }"
              @click="openRecord(r)"
            >
              <div class="history-text">{{ r.text }}</div>
              <span class="muted small" style="white-space: nowrap">{{ recordMeta(r) }}</span>
              <span class="muted small" style="white-space: nowrap">{{ fmtClock(r.createdAt) }}</span>
              <n-button
                size="tiny"
                quaternary
                :disabled="busy"
                @click.stop="downloadRecord(r)"
              >
                下载
              </n-button>
            </div>
          </div>
          <div v-else class="empty-state">暂无生成记录，生成一次后这里会出现可重播/下载的条目。</div>
        </div>
      </section>
    </main>
  </div>
</template>
