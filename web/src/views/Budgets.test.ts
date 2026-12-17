import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const mocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  confirm: vi.fn(),
  api: {
    listBudgets: vi.fn(),
    createBudget: vi.fn(),
    updateBudget: vi.fn(),
    deleteBudget: vi.fn(),
    listAccounts: vi.fn(),
    listKeys: vi.fn(),
    listBindings: vi.fn(),
    listSites: vi.fn(),
  },
}))

vi.mock('../element', () => ({
  ElMessage: { success: mocks.success, error: mocks.error, warning: mocks.warning },
  ElMessageBox: { confirm: mocks.confirm },
  ElLoading: { install: () => {} },
  provideGlobalConfig: vi.fn(),
  zhCn: {},
}))
vi.mock('../api/client', () => ({ api: mocks.api }))

import Budgets from './Budgets.vue'
import { mountWithApp } from '../test/mount'

enableAutoUnmount(afterEach)

const BUDGETS = [
  {
    id: 1, scope: 'key', scope_id: 5, scope_name: '演示 Key', period: 'total', unit: 'micro',
    limit_micro: 20_000, used_micro: 409, reserved_micro: 0, used_tokens: 0, reserved_tokens: 0,
    enabled: true, note: '金额预算',
  },
  {
    id: 2, scope: 'binding', scope_id: 3, scope_name: 'my-gpt-4o', period: 'day', unit: 'tokens',
    limit_micro: 100_000, used_micro: 0, reserved_micro: 0, used_tokens: 12_345, reserved_tokens: 500,
    enabled: true, note: '按 token 限',
  },
]

function buttonByText(w: any, text: string, index = 0) {
  const btns = w.findAll('button').filter((b: any) => b.text().trim() === text)
  if (!btns[index]) throw new Error(`找不到按钮「${text}」，实际: ${w.findAll('button').map((b: any) => b.text().trim()).join('|')}`)
  return btns[index]
}

async function mountBudgets() {
  const w = mountWithApp(Budgets)
  await flushPromises()
  return w
}

beforeEach(() => {
  sessionStorage.setItem('modles_token', 'jwt-admin')
  sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin', role: 'admin' }))
  setActivePinia(createPinia())
  Object.values(mocks.api).forEach((fn: any) => fn.mockReset())
  mocks.success.mockReset()
  mocks.api.listBudgets.mockResolvedValue({ items: BUDGETS })
  mocks.api.listAccounts.mockResolvedValue({ items: [{ id: 1, name: '演示账户' }] })
  mocks.api.listKeys.mockResolvedValue({ items: [{ id: 5, name: '演示 Key', key_prefix: 'sk-ml' }] })
  mocks.api.listBindings.mockResolvedValue({ items: [{ id: 3, public_name: 'my-gpt-4o' }] })
  mocks.api.listSites.mockResolvedValue({ items: [{ id: 2, name: 'OpenAI 站点' }] })
})

describe('Budgets 页面', () => {
  it('按计量单位渲染：金额用美元、token 用整数；并展示各自的已用/预留', async () => {
    const w = await mountBudgets()
    const text = w.text()
    expect(text).toContain('$0.02') // 20_000 micro 上限
    expect(text).toContain('$0.000409') // 409 micro 已用
    expect(text).toContain('100,000 tokens') // token 上限
    expect(text).toContain('12,345 tokens') // token 已用
    expect(text).toContain('500 tokens') // token 预留中
    expect(text).toContain('金额')
    expect(text).toContain('token')
    expect(text).toContain('演示 Key')
    expect(text).toContain('my-gpt-4o')
  })

  it('token 口径的进度按 token 计算（(12345+500)/100000 ≈ 13%）', async () => {
    const w = await mountBudgets()
    const pct = (w.vm as any).percent(BUDGETS[1])
    expect(pct).toBe(13)
    expect((w.vm as any).percent(BUDGETS[0])).toBe(2) // (409+0)/20000 ≈ 2%
  })

  it('新建 token 预算：单位 tokens 时上限不乘 1e6', async () => {
    mocks.api.createBudget.mockResolvedValue({ id: 3 })
    const w = await mountBudgets()
    await buttonByText(w, '新建预算').trigger('click')
    await flushPromises()
    const f = (w.vm as any).form
    f.scope = 'key'
    f.scope_id = 5
    f.unit = 'tokens'
    f.limit_value = 50_000
    f.note = '按 token 限'
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.createBudget).toHaveBeenCalledTimes(1)
    expect(mocks.api.createBudget.mock.calls[0][0]).toMatchObject({
      scope: 'key', scope_id: 5, period: 'total', unit: 'tokens', limit_micro: 50_000, note: '按 token 限',
    })
  })

  it('新建金额预算：美元换算成微美元提交', async () => {
    mocks.api.createBudget.mockResolvedValue({ id: 4 })
    const w = await mountBudgets()
    await buttonByText(w, '新建预算').trigger('click')
    await flushPromises()
    const f = (w.vm as any).form
    f.scope = 'global'
    f.unit = 'micro'
    f.limit_value = 1.5
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.createBudget.mock.calls[0][0]).toMatchObject({
      scope: 'global', scope_id: 0, unit: 'micro', limit_micro: 1_500_000,
    })
  })

  it('编辑 token 预算：表单回填原始 token 数（不除以 1e6），保存带 unit', async () => {
    mocks.api.updateBudget.mockResolvedValue({})
    const w = await mountBudgets()
    await buttonByText(w, '编辑', 1).trigger('click') // 第二行是 token 预算
    await flushPromises()
    const f = (w.vm as any).form
    expect(f.unit).toBe('tokens')
    expect(f.limit_value).toBe(100_000)
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.updateBudget).toHaveBeenCalledWith(2, expect.objectContaining({ unit: 'tokens', limit_micro: 100_000 }))
  })

  it('未选作用对象时提示并不提交', async () => {
    const w = await mountBudgets()
    await buttonByText(w, '新建预算').trigger('click')
    await flushPromises()
    await buttonByText(w, '保存').trigger('click')
    expect(mocks.warning).toHaveBeenCalledWith('请选择作用对象')
    expect(mocks.api.createBudget).not.toHaveBeenCalled()
  })

  it('删除预算需确认后调用接口', async () => {
    mocks.confirm.mockResolvedValue('confirm')
    mocks.api.deleteBudget.mockResolvedValue({})
    const w = await mountBudgets()
    await buttonByText(w, '删除', 0).trigger('click')
    await flushPromises()
    expect(mocks.confirm).toHaveBeenCalled()
    expect(mocks.api.deleteBudget).toHaveBeenCalledWith(1)
  })
})
