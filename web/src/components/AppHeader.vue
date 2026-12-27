<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { NAvatar, NDropdown } from 'naive-ui'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()

const initial = computed(() => (auth.user?.name || auth.user?.email || '?').slice(0, 1).toUpperCase())
const menuOptions = [{ label: '退出登录', key: 'logout' }]

async function onMenuSelect(key: string) {
  if (key === 'logout') {
    await auth.logout()
    router.push('/login')
  }
}
</script>

<template>
  <header class="app-header">
    <div class="container app-header-inner">
      <router-link to="/studio" class="brand-lockup">
        <img class="brand-mark" src="/brand/icon.svg" alt="" width="28" height="28" />
        <span class="brand" style="font-size: 19px">Neuvoices</span>
      </router-link>
      <nav class="app-nav">
        <router-link to="/studio">生成工作台</router-link>
        <router-link to="/voices">音色克隆</router-link>
      </nav>
      <div v-if="auth.user" class="app-header-right">
        <n-dropdown :options="menuOptions" trigger="click" @select="onMenuSelect">
          <button type="button" class="user-chip">
            <n-avatar round :size="28" :src="auth.user.avatarUrl || undefined">{{ initial }}</n-avatar>
            <span class="user-name">{{ auth.user.name || auth.user.email }}</span>
          </button>
        </n-dropdown>
      </div>
    </div>
  </header>
</template>
