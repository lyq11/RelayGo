import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// 路由守卫测试只关心跳转结果，把页面组件替换成轻量桩（避免加载整棵页面依赖）
vi.mock('./views/Usage.vue', () => ({ default: { template:'<div>客户首页</div>' } }))
vi.mock('./api/client', () => ({api:{checkEntry: vi.fn(async (entry:string)=>({valid:entry==='a'.repeat(32)}))}}))
vi.mock('./views/Login.vue', () => ({ default: { name: 'LoginStub', template: '<div>login</div>' } }))
vi.mock('./layouts/MainLayout.vue', () => ({ default: { name: 'LayoutStub', template: '<router-view />' } }))
vi.mock('./views/Dashboard.vue', () => ({ default: { name: 'DashboardStub', template: '<div>dashboard</div>' } }))
vi.mock('./views/Keys.vue', () => ({ default: { name: 'KeysStub', template: '<div>keys</div>' } }))
vi.mock('./views/Sites.vue', () => ({ default: { name: 'SitesStub', template: '<div>sites</div>' } }))
vi.mock('./views/Logs.vue', () => ({ default: { name: 'LogsStub', template: '<div>logs</div>' } }))

async function freshRouter() {
  vi.resetModules()
  const mod = await import('./router')
  return mod.default
}

beforeEach(() => {
  sessionStorage.clear()
  setActivePinia(createPinia())
})

describe('路由守卫', () => {
  it('公开路径不会显示管理登录，只有有效入口可打开',async()=>{
    const router=await freshRouter()
    for (const path of ['/','/login','/dashboard','/entry/'+'b'.repeat(32)]) {
      await router.push(path)
      expect(['usage','home']).toContain(router.currentRoute.value.name)
    }
    await router.push('/entry/'+'a'.repeat(32))
    expect(router.currentRoute.value.name).toBe('login')
  })
  it('未登录访问受保护页面 → 跳转客户首页', async () => {
    const router = await freshRouter()
    await router.push('/keys')
    expect(router.currentRoute.value.name).toBe('home')
  })

  it('已登录访问登录页 → 跳转客户中心', async () => {
    sessionStorage.setItem('modles_token', 't')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'u', role: 'account' }))
    const router = await freshRouter()
    await router.push('/login')
    expect(router.currentRoute.value.name).toBe('usage')
  })

  it('普通账户访问仅管理员页面 → 跳转客户中心', async () => {
    sessionStorage.setItem('modles_token', 't')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'u', role: 'account', account_id: 3 }))
    const router = await freshRouter()
    await router.push('/sites')
    expect(router.currentRoute.value.name).toBe('usage')
  })

  it('管理员访问管理员页面 → 正常进入', async () => {
    sessionStorage.setItem('modles_token', 't')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin', role: 'admin' }))
    const router = await freshRouter()
    await router.push('/sites')
    expect(router.currentRoute.value.name).toBe('sites')
  })

  it('普通账户统一进入客户中心', async () => {
    sessionStorage.setItem('modles_token', 't')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'u', role: 'account', account_id: 3 }))
    const router = await freshRouter()
    await router.push('/keys')
    expect(router.currentRoute.value.name).toBe('usage')
  })

  it('未知路径重定向到首页', async () => {
    const router = await freshRouter()
    await router.push('/no-such-page')
    expect(router.currentRoute.value.name).toBe('home')
  })
})
