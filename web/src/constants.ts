export const LANGUAGE_LABELS: Record<string, string> = {
  en: '英语',
  fr: '法语',
  de: '德语',
  es: '西班牙语',
  pt: '葡萄牙语',
  it: '意大利语',
  ko: '韩语',
  zh: '中文',
  ja: '日语',
}

export function langLabel(code: string): string {
  return LANGUAGE_LABELS[code] ?? code
}

export function baseLang(code: string): string {
  return code.split(/[-_]/)[0].toLowerCase()
}

export const LANGUAGE_OPTIONS = Object.entries(LANGUAGE_LABELS).map(([value, label]) => ({
  value,
  label: `${label} (${value})`,
}))

export interface TextExample {
  lang: string
  label: string
  text: string
}

export const TEXT_EXAMPLES: TextExample[] = [
  {
    lang: 'zh',
    label: '中文示例',
    text: '你好，欢迎来到 Neuvoices。在这里，你可以用几秒钟生成自然流畅的语音，并实时看到每个词的时间戳。',
  },
  {
    lang: 'en',
    label: 'English',
    text: 'Hello, and welcome to Neuvoices. Turn any text into natural speech in seconds, with word timings and voice cloning that run right on your machine.',
  },
  {
    lang: 'ja',
    label: '日本語',
    text: 'こんにちは、ニューボイスへようこそ。短いテキストから自然な音声を作り、単語ごとのタイミングをリアルタイムで確認できます。',
  },
]

export const MAX_TEXT_CHARS = 600

export type SynthEngine = 'neutts' | 'mili'

export interface MiliVoice {
  id: string
  label: string
  desc: string
  gender: string
  language: string
}

export const MILI_VOICES: MiliVoice[] = [
  { id: 'suqing', label: '苏晴', desc: '清亮女声', gender: '女声', language: 'zh' },
  { id: 'linxi', label: '林溪', desc: '温柔女声', gender: '女声', language: 'zh' },
  { id: 'luchuan', label: '陆川', desc: '沉稳男声', gender: '男声', language: 'zh' },
]

export const MILI_EXAMPLES: TextExample[] = [
  {
    lang: 'zh',
    label: '中文示例',
    text: '一行人去中国银行，重新办理重要业务。行长出来迎接，大家都很高兴。',
  },
  {
    lang: 'zh',
    label: '中英混读',
    text: '今天的 meeting 改到下午三点，记得带上 laptop 和最新的 report。',
  },
  {
    lang: 'en',
    label: 'English',
    text: 'Hello, this is mili-tts running right in your browser.',
  },
]

export const MILI_SPEED_OPTIONS = [
  { label: '0.8× 稍慢', value: 0.8 },
  { label: '1.0× 标准', value: 1.0 },
  { label: '1.2× 稍快', value: 1.2 },
  { label: '1.5× 快速', value: 1.5 },
]

export const MILI_PITCH_OPTIONS = [
  { label: '-2 半音 低沉', value: -2 },
  { label: '0 原声', value: 0 },
  { label: '+2 半音 明亮', value: 2 },
]

export const OAUTH_ERROR_MESSAGES: Record<string, string> = {
  state_missing: '登录会话已失效（缺少 state），请重新点击登录。',
  state_invalid: '登录状态无效，请重新点击登录。',
  state_mismatch: '登录状态校验失败（state 不一致），请重试。',
  oauth_denied: '你取消了第三方授权。',
  code_missing: '第三方未返回授权码，请重试。',
  provider_unavailable: '登录服务未配置或暂不可用。',
  oauth_failed: '与第三方账号交换登录信息失败，请稍后重试。',
  user_failed: '保存账号信息失败，请稍后重试。',
  session_failed: '创建登录会话失败，请稍后重试。',
  callback_failed: '登录回调处理失败，请重新登录。',
}
