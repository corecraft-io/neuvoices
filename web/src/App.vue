<script setup lang="ts">
import {
  NConfigProvider,
  NDialogProvider,
  NMessageProvider,
  dateZhCN,
  zhCN,
  type GlobalThemeOverrides,
} from 'naive-ui'
import AppFooter from './components/AppFooter.vue'

const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#1c6b4a',
    primaryColorHover: '#24805a',
    primaryColorPressed: '#124b34',
    primaryColorSuppl: '#1c6b4a',
    infoColor: '#2f7a5c',
    errorColor: '#b42318',
    warningColor: '#b7791f',
    successColor: '#1c6b4a',
    bodyColor: '#fffdf4',
    cardColor: '#fffdf4',
    modalColor: '#fffdf4',
    popoverColor: '#ffffff',
    textColorBase: '#17231d',
    textColor1: '#17231d',
    textColor2: '#2b3a33',
    textColor3: '#55645c',
    borderColor: '#dfe6e2',
    dividerColor: '#dfe6e2',
    borderRadius: '12px',
    fontFamily:
      "Nunito, 'PingFang SC', 'Hiragino Sans GB', 'Noto Sans CJK SC', 'Microsoft YaHei', system-ui, -apple-system, sans-serif",
  },
  Button: {
    borderRadiusTiny: '999px',
    borderRadiusSmall: '999px',
    borderRadiusMedium: '999px',
    borderRadiusLarge: '999px',
  },
  Card: {
    borderRadius: '20px',
  },
  Input: {
    color: '#ffffff',
    colorFocus: '#ffffff',
    border: '1px solid #dfe6e2',
    borderFocus: '1px solid #1c6b4a',
    borderHover: '1px solid #8fb3a2',
    borderRadius: '12px',
    textColor: '#17231d',
    placeholderColor: '#7c8a82',
  },
  Select: {
    peers: {
      InternalSelection: {
        color: '#ffffff',
        colorActive: '#ffffff',
        border: '1px solid #dfe6e2',
        borderFocus: '1px solid #1c6b4a',
        borderHover: '1px solid #8fb3a2',
        borderRadius: '12px',
      },
    },
  },
}
</script>

<template>
  <n-config-provider :locale="zhCN" :date-locale="dateZhCN" :theme-overrides="themeOverrides">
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
