import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const mocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  confirm: vi.fn(),
  api: {
    listSites: vi.fn(),
    siteBalances:vi.fn(),
    previewBalance:vi.fn(),
    createSite: vi.fn(),
    updateSite: vi.fn(),
    deleteSite: vi.fn(),
    testSite: vi.fn(),
    syncSiteModels: vi.fn(),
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

import Sites from './Sites.vue'
import { mountWithApp } from '../test/mount'

enableAutoUnmount(afterEach)

const SITES = [
  {
    id: 1, name: 'OpenAI 主账号', protocol: 'openai', base_url: 'https://api.openai.com/v1',
    api_key_hint: 'sk-…abcd', headers: {}, timeout_ms: 600000, max_concurrency: 0,
    inject_stream_usage: true, enabled: true, note: '',
  },
  {
    id: 2, name: 'Anthropic 官方', protocol: 'anthropic', base_url: 'https://api.anthropic.com/v1',
    api_key_hint: 'sk-ant…wxyz', headers: {}, timeout_ms: 600000, max_concurrency: 0,
    inject_stream_usage: false, enabled: true, note: '',
  },
]

function buttonByText(w: any, text: string, index = 0) {
  const btns = w.findAll('button').filter((b: any) => b.text().trim() === text)
  if (!btns[index]) throw new Error(`找不到按钮「${text}」，实际: ${w.findAll('button').map((b: any) => b.text().trim()).join('|')}`)
  return btns[index]
}

async function mountSites() {
  const w = mountWithApp(Sites)
  await flushPromises()
  return w
}

beforeEach(() => {
  sessionStorage.setItem('modles_token', 'jwt-admin')
  sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin', role: 'admin' }))
  setActivePinia(createPinia())
  Object.values(mocks.api).forEach((fn: any) => fn.mockReset())
  mocks.success.mockReset()
  mocks.warning.mockReset()
  mocks.api.siteBalances.mockResolvedValue({items:[]})
  mocks.api.listSites.mockResolvedValue({ items: SITES })
  mocks.api.createSite.mockResolvedValue({ id: 9 })
  mocks.api.updateSite.mockResolvedValue({})
})

describe('Sites 页面', () => {
  it('离线 Lua 试跑使用样例，未向站点发请求',async()=>{
    mocks.api.previewBalance.mockResolvedValue({is_available:true,balance_infos:[{currency:'USD',total_balance:'12.50'}]})
    const w=await mountSites()
    await buttonByText(w,'Lua 试跑').trigger('click')
    await flushPromises()
    const run=Array.from(document.querySelectorAll('button')).find(el=>el.textContent?.trim()==='运行样例')
    expect(run).toBeDefined()
    run!.click()
    await flushPromises()
    expect(mocks.api.previewBalance).toHaveBeenCalledWith(expect.stringContaining('tonumber'),{data:{remaining:1250}})
    expect(document.body.textContent).toContain('USD 12.50')
  })
  it('列表展示协议标签（OpenAI 兼容 / Anthropic）与关键字段', async () => {
    const w = await mountSites()
    const text = w.text()
    expect(text).toContain('OpenAI 主账号')
    expect(text).toContain('Anthropic 官方')
    expect(text).toContain('OpenAI 兼容')
    expect(text).toContain('Anthropic')
    expect(text).toContain('https://api.anthropic.com/v1')
    expect(text).toContain('600s')
  })

  it('新建 Anthropic 站点：提交 protocol=anthropic 且 inject_stream_usage=false', async () => {
    const w = await mountSites()
    await buttonByText(w, '接入新站点').trigger('click')
    await flushPromises()
    const f = (w.vm as any).form
    expect(f.protocol).toBe('openai') // 默认值
    // 回归保护：对话框里的 el-select / el-input-number 等按需组件能正常渲染
    expect(w.find('.el-select').exists()).toBe(true)
    expect(w.find('.el-dialog').exists()).toBe(true)
    f.name = 'Claude 官方'
    f.protocol = 'anthropic'
    f.base_url = 'https://api.anthropic.com/v1'
    f.api_key = 'sk-ant-xxxx'
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.createSite).toHaveBeenCalledTimes(1)
    expect(mocks.api.createSite.mock.calls[0][0]).toMatchObject({
      name: 'Claude 官方',
      protocol: 'anthropic',
      base_url: 'https://api.anthropic.com/v1',
      api_key: 'sk-ant-xxxx',
      inject_stream_usage: false,
      enabled: true,
    })
  })

  it('编辑已有 OpenAI 站点改为 Anthropic：提交 protocol 变更', async () => {
    const w = await mountSites()
    await buttonByText(w, '编辑', 0).trigger('click')
    await flushPromises()
    const f = (w.vm as any).form
    expect(f.id).toBe(1)
    expect(f.protocol).toBe('openai')
    expect(f.api_key).toBe('') // 编辑时不回填明文 key
    f.protocol = 'anthropic'
    await buttonByText(w, '保存').trigger('click')
    await flushPromises()
    expect(mocks.api.updateSite).toHaveBeenCalledTimes(1)
    const [id, body] = mocks.api.updateSite.mock.calls[0]
    expect(id).toBe(1)
    expect(body).toMatchObject({ protocol: 'anthropic', inject_stream_usage: false })
  })

  it('缺少名称或 Base URL 时只提示不提交', async () => {
    const w = await mountSites()
    await buttonByText(w, '接入新站点').trigger('click')
    await flushPromises()
    await buttonByText(w, '保存').trigger('click')
    expect(mocks.warning).toHaveBeenCalledWith('请填写站点名称和 Base URL')
    expect(mocks.api.createSite).not.toHaveBeenCalled()
  })

  it('测试连通性 / 同步模型 按钮调用对应接口并提示结果', async () => {
    mocks.api.testSite.mockResolvedValue({ ok: true, model_count: 3, latency_ms: 42 })
    mocks.api.syncSiteModels.mockResolvedValue({ created: 2, existing: 1, total: 3 })
    const w = await mountSites()
    await buttonByText(w, '测试连通性', 0).trigger('click')
    await flushPromises()
    expect(mocks.api.testSite).toHaveBeenCalledWith(1)
    expect(mocks.success).toHaveBeenCalledWith(expect.stringContaining('连通正常'))

    await buttonByText(w, '同步模型', 0).trigger('click')
    await flushPromises()
    expect(mocks.api.syncSiteModels).toHaveBeenCalledWith(1)
    expect(mocks.success).toHaveBeenCalledWith(expect.stringContaining('新增 2 个'))
  })

  it('连通性测试失败时提示错误信息', async () => {
    mocks.api.testSite.mockResolvedValue({ ok: false, error: 'connection refused' })
    const w = await mountSites()
    await buttonByText(w, '测试连通性', 1).trigger('click')
    await flushPromises()
    expect(mocks.api.testSite).toHaveBeenCalledWith(2)
    expect(mocks.error).toHaveBeenCalledWith(expect.stringContaining('connection refused'))
  })
})
