<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NSpin, useMessage } from 'naive-ui'
import { api } from '../api/client'
import { OAUTH_ERROR_MESSAGES } from '../constants'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const message = useMessage()

const redirect = computed(() => {
  const r = route.query.redirect
  return typeof r === 'string' && r.startsWith('/') && !r.startsWith('//') ? r : '/studio'
})
const oauthError = computed(() => {
  const e = route.query.error
  if (typeof e !== 'string' || !e) return ''
  return OAUTH_ERROR_MESSAGES[e] ?? `登录失败（${e}）`
})

const loadingInfo = ref(true)
const infoError = ref('')
const enabledProviders = ref<string[]>([])
const devLoginEnabled = ref(false)
const devLoginLoading = ref(false)

const googleEnabled = computed(() => enabledProviders.value.includes('google'))
const githubEnabled = computed(() => enabledProviders.value.includes('github'))
const anyOAuthEnabled = computed(() => googleEnabled.value || githubEnabled.value)

onMounted(async () => {
  try {
    const info = await api.authInfo()
    enabledProviders.value = info.enabledProviders
    devLoginEnabled.value = info.devLogin
  } catch (e) {
    infoError.value = e instanceof Error ? e.message : '无法获取登录方式配置'
  } finally {
    loadingInfo.value = false
  }
})

function oauth(provider: 'google' | 'github') {
  auth.loginWith(provider, redirect.value)
}

async function devLogin() {
  devLoginLoading.value = true
  try {
    await auth.devLogin()
    message.success('已使用本地开发账号登录')
    router.replace(redirect.value)
  } catch (e) {
    message.error(e instanceof Error ? e.message : '本地开发登录失败')
  } finally {
    devLoginLoading.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <div class="login-grid">
      <section class="login-hero">
        <img class="login-logo" src="/brand/logo.svg" alt="Neuvoices · Local TTS Studio" width="218" height="54" />
        <h1>
          把文字变成
          <span class="brand">有声音的表达</span>
        </h1>
        <p>
          双引擎：NeuTTS Mini 1（9 种语言、22 音色、流式播放与词级时间戳）与 mili-tts（中文 / 英文 3 音色，浏览器本地运行），支持几秒钟的音色克隆。
        </p>
        <div class="login-stats">
          <div><strong>22</strong><span>个内置音色</span></div>
          <div><strong>9</strong><span>种语言</span></div>
          <div><strong>5~8s</strong><span>克隆参考录音</span></div>
        </div>
        <ul class="feature-list">
          <li><span class="feature-dot" />边生成边播放，首块延迟几十毫秒</li>
          <li><span class="feature-dot" />词级时间戳，朗读进度实时高亮</li>
          <li><span class="feature-dot" />上传 5~8 秒录音即可克隆音色</li>
          <li><span class="feature-dot" />22 个内置音色，覆盖 9 种语言</li>
        </ul>
      </section>

      <section class="panel login-card">
        <h2 style="margin: 0 0 4px; font-size: 19px">登录 / 注册</h2>
        <p class="muted small" style="margin: 0 0 18px">首次使用第三方账号登录会自动创建账号</p>

        <n-alert v-if="oauthError" type="error" :bordered="false" style="margin-bottom: 14px">
          {{ oauthError }}
        </n-alert>
        <n-alert v-if="infoError" type="warning" :bordered="false" style="margin-bottom: 14px">
          {{ infoError }}
        </n-alert>

        <div v-if="loadingInfo" style="padding: 18px 0; text-align: center">
          <n-spin size="small" />
        </div>
        <template v-else>
          <button type="button" class="oauth-btn google" :disabled="!googleEnabled" @click="oauth('google')">
            <svg viewBox="0 0 48 48" aria-hidden="true">
              <path
                fill="#FFC107"
                d="M43.6 20.1H42V20H24v8h11.3C33.7 32.7 29.3 36 24 36c-6.6 0-12-5.4-12-12s5.4-12 12-12c3.1 0 5.9 1.2 8 3.1l5.7-5.7C34.1 6.1 29.3 4 24 4 12.9 4 4 12.9 4 24s8.9 20 20 20 20-8.9 20-20c0-1.3-.1-2.6-.4-3.9z"
              />
              <path
                fill="#FF3D00"
                d="M6.3 14.7l6.6 4.8C14.7 15.1 19 12 24 12c3.1 0 5.9 1.2 8 3.1l5.7-5.7C34.1 6.1 29.3 4 24 4 16.3 4 9.7 8.3 6.3 14.7z"
              />
              <path
                fill="#4CAF50"
                d="M24 44c5.2 0 9.9-2 13.4-5.2l-6.2-5.2C29.2 35.1 26.7 36 24 36c-5.3 0-9.7-3.3-11.3-8l-6.5 5C9.5 39.6 16.2 44 24 44z"
              />
              <path
                fill="#1976D2"
                d="M43.6 20.1H42V20H24v8h11.3c-.8 2.2-2.2 4.1-4.1 5.5l6.2 5.2C37 38.2 44 33 44 24c0-1.3-.1-2.6-.4-3.9z"
              />
            </svg>
            使用 Google 账号登录
          </button>
          <button type="button" class="oauth-btn github" :disabled="!githubEnabled" @click="oauth('github')">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path
                fill="currentColor"
                d="M12 .5C5.7.5.5 5.7.5 12c0 5.1 3.3 9.4 7.9 10.9.6.1.8-.3.8-.6v-2c-3.2.7-3.9-1.5-3.9-1.5-.5-1.3-1.3-1.7-1.3-1.7-1.1-.7.1-.7.1-.7 1.2.1 1.8 1.2 1.8 1.2 1 1.8 2.8 1.3 3.5 1 .1-.8.4-1.3.8-1.6-2.6-.3-5.3-1.3-5.3-5.8 0-1.3.5-2.3 1.2-3.1-.1-.3-.5-1.5.1-3.1 0 0 1-.3 3.2 1.2a11 11 0 0 1 5.8 0c2.2-1.5 3.2-1.2 3.2-1.2.6 1.6.2 2.8.1 3.1.8.8 1.2 1.8 1.2 3.1 0 4.5-2.7 5.5-5.3 5.8.4.4.8 1.1.8 2.2v3.3c0 .3.2.7.8.6 4.6-1.5 7.9-5.8 7.9-10.9C23.5 5.7 18.3.5 12 .5z"
              />
            </svg>
            使用 GitHub 账号登录
          </button>

          <p v-if="!anyOAuthEnabled" class="muted small" style="margin: 12px 0 0">
            尚未配置 OAuth 凭据：请在启动后端前设置 GOOGLE_CLIENT_ID / GOOGLE_CLIENT_SECRET 或
            GITHUB_CLIENT_ID / GITHUB_CLIENT_SECRET（详见 README）。
          </p>

          <template v-if="devLoginEnabled">
            <div class="oauth-divider">本地开发</div>
            <n-button block secondary :loading="devLoginLoading" @click="devLogin">
              一键本地开发登录（仅 127.0.0.1 可用）
            </n-button>
            <p class="muted small" style="margin: 10px 0 0">
              仅用于本地体验；生产环境请在 etc/neuvoices.yaml 中关闭 Auth.DevLogin。
            </p>
          </template>
        </template>
      </section>
    </div>
    <p class="legal-links">
      登录即表示你同意
      <a href="/terms.html">服务条款</a>
      与
      <a href="/privacy.html">隐私权政策</a>
    </p>
  </div>
</template>
