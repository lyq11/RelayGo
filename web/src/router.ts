import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'
import { api } from './api/client'
import { useAuthStore } from './stores/auth'

const routes: RouteRecordRaw[] = [
  { path: '/', name: 'home', component: () => import('./views/Usage.vue'), meta: { public: true } },
  { path: '/login', redirect: { name:'usage' } },
  { path: '/usage', name: 'usage', component: () => import('./views/Usage.vue'), meta: { public: true } },
  { path: '/entry/:entry([a-f0-9]{32})', name: 'login', props: true, component: () => import('./views/Login.vue'), meta: { public: true } },
  {
    path: '/',
    component: () => import('./layouts/MainLayout.vue'),
    children: [
      { path: 'dashboard', name: 'dashboard', component: () => import('./views/Dashboard.vue'), meta: { title: '概览' } },
      { path: 'logs', name: 'logs', component: () => import('./views/Logs.vue'), meta: { title: '请求日志' } },
      { path: 'stats', name: 'stats', component: () => import('./views/Stats.vue'), meta: { title: '统计报表' } },
      { path: 'keys', name: 'keys', component: () => import('./views/Keys.vue'), meta: { title: 'API Key' } },
      { path: 'budgets', name: 'budgets', component: () => import('./views/Budgets.vue'), meta: { title: '预算' } },
      { path: 'sites', name: 'sites', component: () => import('./views/Sites.vue'), meta: { title: '上游站点', admin: true } },
      { path: 'local-upstream', name: 'localUpstream', component: () => import('./views/LocalUpstream.vue'), meta: { title: '本地上游', admin: true } },
      { path: 'site-models', name: 'siteModels', component: () => import('./views/SiteModels.vue'), meta: { title: '上游模型', admin: true } },
      { path: 'bindings', name: 'bindings', component: () => import('./views/Bindings.vue'), meta: { title: '绑定层', admin: true } },
      { path: 'vouchers', name: 'vouchers', component: () => import('./views/Vouchers.vue'), meta: { title: '兑换码管理', admin: true } },
      { path: 'commerce', name: 'commerce', component: () => import('./views/Commerce.vue'), meta: { title: '定价与利润', admin: true } },
      { path: 'accounts', name: 'accounts', component: () => import('./views/Accounts.vue'), meta: { title: '账户', admin: true } },
      { path: 'users', name: 'users', component: () => import('./views/Users.vue'), meta: { title: '控制台用户', admin: true } },
      { path: 'audit', name: 'audit', component: () => import('./views/AuditLogs.vue'), meta: { title: '操作审计', admin: true } },
      { path: 'profile', name: 'profile', component: () => import('./views/Profile.vue'), meta: { title: '个人设置' } },
    ],
  },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

const router = createRouter({ history: createWebHashHistory(), routes })

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (to.name === 'usage') return true
  if (auth.isLoggedIn) {
    if (!auth.isAdmin) return { name: 'usage' }
    if (to.name === 'home' || to.name === 'login') return { name: 'dashboard' }
    return true
  }
  if (to.name === 'home') return true
  if (to.name === 'login') {
    try {
      if ((await api.checkEntry(String(to.params.entry))).valid) return true
    } catch { /* On failure, stay on the public site. */ }
  }
  return { name: 'home', replace: true }
})

export default router
