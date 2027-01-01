<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NCollapse, NCollapseItem, NInput, NSelect, useMessage } from 'naive-ui'
import AppHeader from '../components/AppHeader.vue'
import { useStreamSynth, type SynthRecord } from '../composables/useStreamSynth'
import {
  LANGUAGE_LABELS,
  LANGUAGE_OPTIONS,
  MAX_TEXT_CHARS,
  TEXT_EXAMPLES,
  baseLang,
  langLabel,
  type TextExample,
} from '../constants'
import { useAuthStore } from '../stores/auth'
import { useVoicesStore } from '../stores/voices'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const auth = useAuthStore()
const voiceStore = useVoicesStore()

const {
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
  start: startSynth,
  cancel: cancelSynth,
  replay: replayRecord,
  download: downloadRecord,
  dispose: disposeSynth,
} = useStreamSynth()

const text = ref('')
const language = ref('zh')
const voiceName = ref('')
const seedText = ref('')
const tickerRef = ref<HTMLElement | null>(null)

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

watch(language, () => {
  pickDefaultVoice()
  localStorage.setItem('nv.lastLang', language.value)
})

watch(voiceName, (v) => {
  if (v) localStorage.setItem('nv.lastVoice', v)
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
  disposeSynth()
})

function onWindowKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && busy.value) {
    cancelSynth()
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
    cancelSynth()
    return
  }
  if (!canSubmit.value) return
  let seed: number | null = null
  const rawSeed = seedText.value.trim()
  if (rawSeed) {
    if (!/^\d+$/.test(rawSeed) || !Number.isSafeInteger(Number(rawSeed))) {
      message.warning('seed 需为非负整数（留空表示随机）')
      return
    }
    seed = Number(rawSeed)
  }
  startSynth({ text: text.value, voice: voiceName.value, language: language.value, seed })
}

function onTextareaKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    e.preventDefault()
    generate()
  }
}

function applyExample(ex: TextExample) {
  text.value = ex.text
  language.value = ex.lang
}

async function replayCurrent() {
  if (current.value) await replayRecord(current.value)
}

async function openRecord(r: SynthRecord) {
  if (!busy.value) await replayRecord(r)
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
  switch (phase.value) {
    case 'idle':
      return '等待生成'
    case 'connecting':
      return '连接中…'
    case 'queued':
      return '排队中…'
    case 'waiting_first_audio':
      return '等待首块音频…'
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
</script>

<template>
  <div class="page">
    <AppHeader />
    <section class="page-hero">
      <div class="container">
        <h1>输入文字，听见自然的声音</h1>
        <p class="hero-lead">本地实时语音合成：边生成边播放，支持 9 种语言、22 个内置音色与自己的克隆音色。</p>
      </div>
    </section>
    <main class="container studio-grid">
      <!-- 左栏：输入与配置 -->
      <section class="panel">
        <div class="panel-title">
          <span>生成语音</span>
        </div>

        <div class="field-label">
          <span>文本</span>
          <span class="char-count" :class="{ over: overLimit }">{{ charCount }} / {{ MAX_TEXT_CHARS }}</span>
        </div>
        <n-input
          v-model:value="text"
          type="textarea"
          :autosize="{ minRows: 7, maxRows: 13 }"
          placeholder="输入要朗读的文字（支持中文、英语、日语等 9 种语言）…"
          :disabled="busy"
          @keydown="onTextareaKeydown"
        />
        <div v-if="overLimit" class="small" style="color: var(--nv-red); margin-top: 6px">
          文本过长（上限 {{ MAX_TEXT_CHARS }} 字符，约 30 秒）：请分段后再生成。
        </div>
        <div style="display: flex; gap: 8px; flex-wrap: wrap; margin-top: 8px">
          <n-button
            v-for="ex in TEXT_EXAMPLES"
            :key="ex.label"
            size="tiny"
            secondary
            :disabled="busy"
            @click="applyExample(ex)"
          >
            {{ ex.label }}
          </n-button>
        </div>

        <div class="field-label" style="margin-top: 16px">
          <span>语言</span>
          <span class="muted small">决定读音规则与默认音色</span>
        </div>
        <n-select v-model:value="language" :options="LANGUAGE_OPTIONS" :disabled="busy" />

        <div class="field-label" style="margin-top: 16px">
          <span>音色</span>
          <span class="muted small">{{ voiceName || '未选择' }}</span>
        </div>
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

        <n-collapse style="margin-top: 14px">
          <n-collapse-item title="高级选项" name="advanced">
            <div class="field-label" style="margin-bottom: 6px">
              <span>seed</span>
              <span class="muted small">留空随机；固定数字可复现</span>
            </div>
            <n-input v-model:value="seedText" placeholder="例如 42" :disabled="busy" />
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
              <span>{{ langLabel(current.language) }}</span>
              <template v-if="ttfcMs !== null">
                <span class="muted">·</span>
                <span>首块延迟 <strong class="mono">{{ ttfcMs }} ms</strong></span>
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
            在左侧输入文本并点击「生成语音」：音频会边生成边播放，并实时高亮当前词。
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
              <span class="muted small" style="white-space: nowrap">
                {{ langLabel(r.language) }} · {{ r.voice || '默认' }} · {{ fmtTime(r.durationSeconds) }}
                <template v-if="r.cancelled"> · 已取消</template>
                <template v-if="r.ttfcMs !== null"> · 首块 {{ r.ttfcMs }}ms</template>
              </span>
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
