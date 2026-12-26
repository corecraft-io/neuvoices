import { defineStore } from 'pinia'
import { ref } from 'vue'
import type { User } from '../gen/neuvoices/v1/common'
import { api } from '../api/client'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const loaded = ref(false)

  async function fetchMe() {
    try {
      user.value = await api.me()
    } catch {
      user.value = null
    } finally {
      loaded.value = true
    }
  }

  async function logout() {
    try {
      await api.logout()
    } catch {
      // 即使请求失败也清理本地状态
    }
    user.value = null
  }

  function loginWith(provider: 'google' | 'github', redirect = '/studio') {
    window.location.href = api.loginUrl(provider, redirect)
  }

  async function devLogin(email = 'dev@neuvoices.local', name = 'Dev User') {
    user.value = await api.devLogin(email, name)
    loaded.value = true
    return user.value
  }

  return { user, loaded, fetchMe, logout, loginWith, devLogin }
})
