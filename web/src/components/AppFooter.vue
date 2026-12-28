<script setup lang="ts">
import { computed } from 'vue'
import { pageViews } from '../stores/stats'

const formattedViews = computed(() =>
  pageViews.value === null ? '—' : pageViews.value.toLocaleString('zh-CN'),
)
</script>

<template>
  <footer class="site-footer">
    <div class="container site-footer-inner">
      <span>© 2026 Neuvoices · 本地语音生成体验站</span>
      <span class="site-footer-stats">
        页面访问次数
        <strong>{{ formattedViews }}</strong>
      </span>
      <span class="site-footer-links">
        <a href="/privacy.html">隐私权政策</a>
        <span>·</span>
        <a href="/terms.html">服务条款</a>
      </span>
    </div>
  </footer>
</template>
