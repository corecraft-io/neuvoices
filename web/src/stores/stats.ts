import { ref } from 'vue'
import { api } from '../api/client'

// 站点累计页面访问次数；null 表示尚未加载成功
export const pageViews = ref<number | null>(null)

// trackPageVisit 记录一次页面访问并刷新底部展示的数字；统计失败不影响主流程
export async function trackPageVisit() {
  try {
    const res = await api.visitPage()
    const n = Number(res.pageViews)
    if (Number.isFinite(n)) {
      pageViews.value = Math.max(pageViews.value ?? 0, n)
    }
  } catch {
    // 忽略统计接口错误
  }
}
