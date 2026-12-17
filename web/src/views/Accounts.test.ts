import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const mocks = vi.hoisted(() => ({
  push: vi.fn(),
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  confirm: vi.fn(),
  api: {
    listKeys: vi.fn(),
    listBindings: vi.fn(),
    listAccounts: vi.fn(),
    updateAccount:vi.fn(),
    createKey: vi.fn(),
    updateKey: vi.fn(),
    deleteKey: vi.fn(),
    topUpAccount: vi.fn(),
    accountLedger: vi.fn(),
  },
}))

vi.mock('vue-router', () => ({ useRouter: () => ({ push: mocks.push }) }))
vi.mock('../element', () => ({
  ElMessage: { success: mocks.success, error: mocks.error, warning: mocks.warning },
  ElMessageBox: { confirm: mocks.confirm },
  ElLoading: { install: () => {} },
  provideGlobalConfig: vi.fn(),
  zhCn: {},
}))
vi.mock('../api/client', () => ({ api: mocks.api }))

import Accounts from './Accounts.vue'
import { mountWithApp } from '../test/mount'

enableAutoUnmount(afterEach)

function buttonByText(w: any, text: string, index = 0) {
  const btns = w.findAll('button').filter((b: any) => b.text().trim() === text)
  if (!btns[index]) throw new Error(`找不到按钮「${text}」#${index}，实际按钮: ${w.findAll('button').map((b: any) => b.text().trim()).join('|')}`)
  return btns[index]
}

async function mountAccounts() {
  const w = mountWithApp(Accounts)
  await flushPromises()
  return w
}
beforeEach(() => {
  Object.values(mocks.api).forEach((fn: any) => fn.mockReset())
  mocks.api.listAccounts.mockResolvedValue({ items: [{ id: 1, name: '演示账户',slug: 'demo', status: 1, prepaid: true, balance_micro: 1_500_000 }] })
})
describe('账户钱包', () => {
  it('编辑账户保存共享限额和模型白名单', async()=>{
    mocks.api.listBindings.mockResolvedValue({items:[{id:2,public_name:'sample'}]})
    mocks.api.updateAccount.mockResolvedValue({})
    const w=await mountAccounts()
    await buttonByText(w,'编辑').trigger('click')
    await flushPromises()
    const policy={rpm:50,tpm:10000,restricted:true,binding_ids:[2]}
    ;(w.vm as any).form.policy=policy
    await buttonByText(w,'保存').trigger('click')
    await flushPromises()
    expect(mocks.api.updateAccount).toHaveBeenCalledWith(1,expect.objectContaining({policy}))
  })
  it('充值：默认 $10 提交为 amount_micro=10000000，并刷新列表', async () => {
    mocks.api.topUpAccount.mockResolvedValue({ balance_micro: 11_500_000 })
    const w = await mountAccounts()
    await buttonByText(w, '充值', 0).trigger('click')
    await flushPromises()
    expect(w.text()).toContain('当前余额 $1.50')

    mocks.api.listAccounts.mockClear()
    await buttonByText(w, '提交').trigger('click')
    await flushPromises()
    expect(mocks.api.topUpAccount).toHaveBeenCalledWith(1, { amount_micro: 10_000_000, note: '' })
    expect(mocks.success).toHaveBeenCalled()
    expect(mocks.api.listAccounts).toHaveBeenCalled()
  })

  it('充值金额为 0 时只提示不调用接口', async () => {
    const w = await mountAccounts()
    await buttonByText(w, '充值', 0).trigger('click')
    await flushPromises()
    ;(w.vm as any).topupForm.amount_usd = 0
    await buttonByText(w, '提交').trigger('click')
    expect(mocks.warning).toHaveBeenCalledWith('金额不能为 0')
    expect(mocks.api.topUpAccount).not.toHaveBeenCalled()
  })

  it('账本：拉取第一页流水并渲染类型标签与余额', async () => {
    mocks.api.accountLedger.mockResolvedValue({
      balance_micro: 999_844,
      total: 2,
      items: [
        { id: 2, reason: 'usage', delta_micro: -156, balance_after_micro: 999_844, ref_request_id: 'req_abc', note: '', actor: '', created_at: '2026-12-17T10:00:00' },
        { id: 1, reason: 'topup', delta_micro: 1_000_000, balance_after_micro: 1_000_000, ref_request_id: '', note: '冒烟充值', actor: 'admin', created_at: '2026-12-17T09:00:00' },
      ],
    })
    const w = await mountAccounts()
    await buttonByText(w, '账本', 0).trigger('click')
    await flushPromises()
    expect(mocks.api.accountLedger).toHaveBeenCalledWith(1, { page: 1, page_size: 20 })
    const text = w.text()
    expect(text).toContain('当前余额')
    expect(text).toContain('$0.999844')
    expect(text).toContain('用量')
    expect(text).toContain('充值')
    expect(text).toContain('req_abc')
    expect(text).toContain('冒烟充值')
  })

})
