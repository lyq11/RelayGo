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
    createKey: vi.fn(),
    updateKey: vi.fn(),
    deleteKey: vi.fn(),
    topUpKey: vi.fn(),
    keyLedger: vi.fn(),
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

import Keys from './Keys.vue'
import { mountWithApp } from '../test/mount'

enableAutoUnmount(afterEach)

const KEYS = [
  {
    id: 1, name: '预付费 Key', key_prefix: 'sk-ml-aa', key_last4: '1111', prepaid: true, balance_micro: 1_500_000,
    allowed_all_bindings: true, rpm_limit: 0, tpm_limit: 0, enabled: true, account_name: '演示账户',
  },
  {
    id: 2, name: '预算 Key', key_prefix: 'sk-ml-bb', key_last4: '2222', prepaid: false, balance_micro: 0,
    allowed_all_bindings: false, binding_ids: [3], rpm_limit: 10, tpm_limit: 1000, enabled: true, account_name: '演示账户',
  },
]

async function mountKeys() {
  const w = mountWithApp(Keys)
  await flushPromises()
  return w
}

function buttonByText(w: any, text: string, index = 0) {
  const btns = w.findAll('button').filter((b: any) => b.text().trim() === text)
  if (!btns[index]) throw new Error(`找不到按钮「${text}」#${index}，实际按钮: ${w.findAll('button').map((b: any) => b.text().trim()).join('|')}`)
  return btns[index]
}

beforeEach(() => {
  // 以管理员身份登录（Key 页对管理员展示账户列与充值按钮）
  sessionStorage.setItem('modles_token', 'jwt-admin')
  sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin', role: 'admin' }))
  setActivePinia(createPinia())
  Object.values(mocks.api).forEach((fn: any) => fn.mockReset())
  mocks.push.mockReset()
  mocks.success.mockReset()
  mocks.confirm.mockReset()
  mocks.api.listKeys.mockResolvedValue({ items: KEYS })
  mocks.api.listBindings.mockResolvedValue({ items: [{ id: 3, public_name: 'my-gpt-4o' }] })
  mocks.api.listAccounts.mockResolvedValue({ items: [{ id: 1, name: '演示账户' }] })
})

describe('Keys 页面', () => {
  it('挂载即拉取列表，只展示 Key 设置和可用模型', async () => {
    const w = await mountKeys()
    expect(mocks.api.listKeys).toHaveBeenCalledWith({ keyword: '' })
    const text = w.text()
    expect(text).toContain('预付费 Key')
    expect(text).not.toContain('$1.50')
    expect(text).not.toContain('充值')
    expect(text).not.toContain('账本')
    expect(text).toContain('my-gpt-4o') // binding_ids [3] 解析成对外模型名
    expect(text).toContain('10 / 1000')
  })

  it('表格列被正确解析渲染（el-table-column 生效，不是裸自定义元素）', async () => {
    const w = await mountKeys()
    expect(w.find('.el-table__body').exists()).toBe(true)
    expect(w.html()).toContain('el-table__cell')
    expect(w.find('.el-table__header').text()).not.toContain('计费方式')
  })

  it('编辑 Key 不提交计费模式', async () => {
    mocks.api.updateKey.mockResolvedValue({})
    const w = await mountKeys()
    await buttonByText(w, '编辑', 0).trigger('click')
    await flushPromises()
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.updateKey).toHaveBeenCalledTimes(1)
    const [id, body] = mocks.api.updateKey.mock.calls[0]
    expect(id).toBe(1)
    expect(body).toMatchObject({ name: '预付费 Key', allowed_all_bindings: true })
    expect(body).not.toHaveProperty('prepaid')
  })

  it('新建 Key：成功后弹出一次性明文对话框', async () => {
    mocks.api.createKey.mockResolvedValue({ key: 'sk-ml-new-secret', data: { id: 9 } })
    const w = await mountKeys()
    await buttonByText(w, '新建 Key').trigger('click')
    await flushPromises()
    ;(w.vm as any).form.name = '新 Key'
    ;(w.vm as any).form.account_id = 1
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.createKey).toHaveBeenCalledTimes(1)
    expect(mocks.api.createKey.mock.calls[0][0]).toMatchObject({ name: '新 Key', account_id: 1 })
    expect(w.text()).toContain('sk-ml-new-secret')
  })
})
