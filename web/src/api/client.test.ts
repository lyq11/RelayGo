import { beforeEach, describe, expect, it, vi } from 'vitest'

const msgError = vi.fn()
vi.mock('../element', () => ({
  ElMessage: {
    error: (...a: any[]) => msgError(...a),
    success: vi.fn(),
    warning: vi.fn(),
  },
  ElMessageBox: { confirm: vi.fn() },
  ElLoading: {},
  provideGlobalConfig: vi.fn(),
  zhCn: {},
}))

import { api, http } from './client'

let lastConfig: any
let nextResponse: { status: number; data: any } = { status: 200, data: {} }

http.defaults.adapter = (async (config: any) => {
  lastConfig = config
  const r = nextResponse
  if (r.status >= 400) {
    const err: any = new Error('Request failed with status code ' + r.status)
    err.isAxiosError = true
    err.config = config
    err.response = { status: r.status, statusText: '', data: r.data, headers: {}, config }
    throw err
  }
  return { data: r.data, status: r.status, statusText: 'OK', headers: {}, config }
}) as any

beforeEach(() => {
  lastConfig = null
  nextResponse = { status: 200, data: { ok: true } }
  msgError.mockClear()
  location.hash = ''
  sessionStorage.clear()
})

describe('请求拦截器', () => {
  it('有 token 时带上 Authorization: Bearer', async () => {
    sessionStorage.setItem('modles_token', 'jwt-123')
    await api.listKeys({ keyword: 'a' })
    expect(lastConfig.headers.Authorization).toBe('Bearer jwt-123')
    expect(lastConfig.baseURL).toBe('/api/v1')
    expect(lastConfig.url).toBe('/keys')
    expect(lastConfig.params).toEqual({ keyword: 'a' })
  })
  it('没有 token 时不带 Authorization', async () => {
    await api.me()
    expect(lastConfig.headers.Authorization).toBeUndefined()
  })
})

describe('响应拦截器', () => {
  it('成功时直接返回 data（业务代码不需要 .data）', async () => {
    nextResponse = { status: 200, data: { items: [1, 2], total: 2 } }
    const res: any = await api.listKeys()
    expect(res).toEqual({ items: [1, 2], total: 2 })
  })
  it('失败时抛出后端 error.message 并弹出提示', async () => {
    nextResponse = { status: 402, data: { error: { code: 'insufficient_quota', message: '余额不足' } } }
    await expect(api.listKeys()).rejects.toThrow('余额不足')
    expect(msgError).toHaveBeenCalledWith('余额不足')
  })
  it('登录失败留在客户中心，登录请求不携带旧令牌', async () => {
    location.hash = '#/usage'
    sessionStorage.setItem('modles_token', 'old')
    nextResponse = { status: 401, data: { error: { message: '登录失败' } } }
    await expect(api.login('demo', 'invalid')).rejects.toThrow('登录失败')
    expect(lastConfig.headers.Authorization).toBeUndefined()
    expect(location.hash).toBe('#/usage')
  })

  it('客户会话过期后仍在客户中心', async () => {
    location.hash = '#/usage'
    sessionStorage.setItem('modles_token', 'expired')
    nextResponse = { status: 401, data: {} }
    await expect(api.me()).rejects.toThrow()
    expect(sessionStorage.getItem('modles_token')).toBeNull()
    expect(location.hash).toBe('#/usage')
  })

  it('401 时清理本地登录态并跳转登录页', async () => {
    sessionStorage.setItem('modles_token', 'jwt-123')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin' }))
    nextResponse = { status: 401, data: { error: { message: '未登录' } } }
    await expect(api.me()).rejects.toThrow('未登录')
    expect(sessionStorage.getItem('modles_token')).toBeNull()
    // 401 分支不弹全局错误（直接跳登录页）
    expect(location.hash).toBe('#/login')
  })
})

describe('api 方法的路由与请求体', () => {
  it('topUpAccount 用 POST /accounts/{id}/topup 并带金额', async () => {
    await api.topUpAccount(7, { amount_micro: 5000000, note: '首充' })
    expect(lastConfig.method).toBe('post')
    expect(lastConfig.url).toBe('/accounts/7/topup')
    expect(JSON.parse(lastConfig.data)).toEqual({ amount_micro: 5000000, note: '首充' })
  })
  it('accountLedger 用 GET /accounts/{id}/ledger 并带分页参数', async () => {
    await api.accountLedger(7, { page: 2, page_size: 20 })
    expect(lastConfig.method).toBe('get')
    expect(lastConfig.url).toBe('/accounts/7/ledger')
    expect(lastConfig.params).toEqual({ page: 2, page_size: 20 })
  })
  it('其余常用接口的 method / path 映射', async () => {
    const cases: Array<[() => Promise<any>, string, string]> = [
      [() => api.listKeys({ keyword: 'k' }), 'get', '/keys'],
      [() => api.createKey({ name: 'k' }), 'post', '/keys'],
      [() => api.updateKey(1, { name: 'n' }), 'put', '/keys/1'],
      [() => api.deleteKey(1), 'delete', '/keys/1'],
      [() => api.listBudgets(), 'get', '/budgets'],
      [() => api.listBindings(), 'get', '/bindings'],
      [() => api.listSites(), 'get', '/sites'],
      [() => api.syncSiteModels(2), 'post', '/sites/2/sync-models'],
      [() => api.listLogs({ page: 1 }), 'get', '/logs'],
      [() => api.statsOverview({ from: 'x' }), 'get', '/stats/overview'],
      [() => api.createTarget(3, { site_model_id: 4 }), 'post', '/bindings/3/targets'],
    ]
    for (const [fn, method, url] of cases) {
      await fn()
      expect(lastConfig.method, url).toBe(method)
      expect(lastConfig.url, url).toBe(url)
    }
  })
})
