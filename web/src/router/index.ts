import { defineComponent } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const LegalRedirect = defineComponent({ render: () => null })

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
      meta: { public: true },
    },
    {
      path: '/auth/callback',
      name: 'auth-callback',
      component: () => import('../views/AuthCallbackView.vue'),
      meta: { public: true },
    },
    // 法律页面为独立静态页（web/public/privacy.html、terms.html）；干净 URL 在开发服务器下跳转过去
    {
      path: '/privacy',
      name: 'privacy',
      component: LegalRedirect,
      beforeEnter: () => {
        window.location.replace('/privacy.html')
        return false
      },
      meta: { public: true },
    },
    {
      path: '/terms',
      name: 'terms',
      component: LegalRedirect,
      beforeEnter: () => {
        window.location.replace('/terms.html')
        return false
      },
      meta: { public: true },
    },
    {
      path: '/studio',
      name: 'studio',
      component: () => import('../views/StudioView.vue'),
    },
    {
      path: '/voices',
      name: 'voices',
      component: () => import('../views/VoicesView.vue'),
    },
    { path: '/', redirect: '/studio' },
    { path: '/:pathMatch(.*)*', redirect: '/studio' },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.loaded) {
    await auth.fetchMe()
  }
  if (!to.meta.public && !auth.user) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }
  if (to.name === 'login' && auth.user) {
    return { path: '/studio' }
  }
  return true
})

export default router
