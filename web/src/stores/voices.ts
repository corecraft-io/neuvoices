import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import type { Voice } from '../gen/neuvoices/v1/common'
import { api } from '../api/client'

export const useVoicesStore = defineStore('voices', () => {
  const voices = ref<Voice[]>([])
  const languages = ref<string[]>([])
  const loaded = ref(false)
  const loading = ref(false)

  async function fetchVoices() {
    loading.value = true
    try {
      const resp = await api.listVoices()
      voices.value = resp.voices
      languages.value = resp.languages
      loaded.value = true
    } finally {
      loading.value = false
    }
  }

  const builtin = computed(() => voices.value.filter((v) => v.kind === 'builtin'))
  const cloned = computed(() => voices.value.filter((v) => v.kind === 'cloned'))

  return { voices, languages, loaded, loading, fetchVoices, builtin, cloned }
})
