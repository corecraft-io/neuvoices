<script setup lang="ts">
import {
  NConfigProvider,
  NDialogProvider,
  NMessageProvider,
  darkTheme,
  dateZhCN,
  zhCN,
  type GlobalThemeOverrides,
} from 'naive-ui'
import AppFooter from './components/AppFooter.vue'

const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#7c5cff',
    primaryColorHover: '#9075ff',
    primaryColorPressed: '#6a4bf0',
    primaryColorSuppl: '#7c5cff',
    infoColor: '#22d3ee',
    errorColor: '#f87171',
    warningColor: '#fbbf24',
    successColor: '#34d399',
    bodyColor: '#0b0d14',
    cardColor: '#141a2b',
    modalColor: '#141a2b',
    popoverColor: '#1a2136',
    borderRadius: '10px',
    fontFamily:
      "'Inter', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', system-ui, -apple-system, sans-serif",
  },
  Card: {
    borderRadius: '14px',
  },
  Input: {
    color: 'rgba(11, 13, 20, 0.6)',
    colorFocus: 'rgba(11, 13, 20, 0.85)',
    border: '1px solid rgba(148, 163, 184, 0.22)',
    borderFocus: '1px solid #7c5cff',
    borderHover: '1px solid rgba(124, 92, 255, 0.6)',
  },
  Select: {
    peers: {
      InternalSelection: {
        color: 'rgba(11, 13, 20, 0.6)',
        border: '1px solid rgba(148, 163, 184, 0.22)',
        borderFocus: '1px solid #7c5cff',
        borderHover: '1px solid rgba(124, 92, 255, 0.6)',
      },
    },
  },
}
</script>

<template>
  <n-config-provider :theme="darkTheme" :locale="zhCN" :date-locale="dateZhCN" :theme-overrides="themeOverrides">
    <n-message-provider placement="top">
      <n-dialog-provider>
        <div class="app-shell">
          <router-view />
          <AppFooter />
        </div>
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>
