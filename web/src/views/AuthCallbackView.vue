<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NSpin } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const text = ref('正在完成登录…')

onMounted(async () => {
  await auth.fetchMe()
  const r = route.query.redirect
  const target = typeof r === 'string' && r.startsWith('/') && !r.startsWith('//') ? r : '/studio'
  if (auth.user) {
    router.replace(target)
  } else {
    text.value = '登录状态确认失败，正在返回登录页…'
    router.replace({ path: '/login', query: { error: 'callback_failed' } })
  }
})
</script>

<template>
  <div class="callback-wrap">
    <div style="display: flex; flex-direction: column; align-items: center; gap: 14px">
      <n-spin size="medium" />
      <div class="muted">{{ text }}</div>
    </div>
  </div>
</template>
