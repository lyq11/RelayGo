import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Usage from './Usage.vue'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
vi.mock('../api/client', () => ({ api: {
  announcement:vi.fn(async()=>({published:false})),
  readAnnouncement:vi.fn(),
  registration:vi.fn(async()=>({enabled:true})),
  register:vi.fn(async()=>({})),
  redeem:vi.fn(async()=>({balance_micro:11234567,amount_micro:10000000,ledger_id:88})),
  accountLedger: vi.fn(async () => ({balance_micro: 1234567})),
  statsOverview: vi.fn(async () => ({totals: {requests: 4, charged_micro: 13}})),
  statsTimeseries: vi.fn(async () => ({points: [{bucket:'2026-12-17',requests:4}]})),
  listAccounts: vi.fn(),
  listKeys: vi.fn(async () => ({items:[]})),
  catalog: vi.fn(async()=>({base_url:'https://gateway.example/v1',items:[{model:'test',stream:true,protocols:['Messages']}]})),
  listLogs: vi.fn(async () => ({total:1,items:[{id:1,request_id:'req_sample',requested_model:'sample-model',status_code:200,created_at:'2026-12-17T11:00:00'}]})),
  createKey: vi.fn(async () => ({key:'example-once',data:{id:9,name:'Desktop',key_prefix:'demo',key_last4:'1234',enabled:true}}))
} }))
beforeEach(() => {
  vi.clearAllMocks()
  sessionStorage.clear()
  setActivePinia(createPinia())
})
it('requires login before any account query', () => {
  const page = mount(Usage)
  expect(page.find('form').exists()).toBe(true)
  expect(page.text()).toContain('连接多种大模型')
  expect(page.text()).not.toMatch(/管理登录|管理员|管理后台/)
  expect(page.find('a[href*="entry"]').exists()).toBe(false)
  expect(api.accountLedger).not.toHaveBeenCalled()
  page.unmount()
})
it('uses the bound account and clears figures on logout', async () => {
  const auth=useAuthStore()
  auth.token='test'
  auth.user={role:'account',account_id:7,username:'customer'}
  const page=mount(Usage)
  await flushPromises()
  expect(api.listAccounts).not.toHaveBeenCalled()
  expect(api.accountLedger).toHaveBeenCalledWith(7,{page_size:1})
  expect(api.statsOverview).toHaveBeenCalledWith(expect.objectContaining({account_id:7}))
  expect(page.text()).toContain('$1.234567')
  expect(page.text()).toContain('2026-12-17')
  await page.get('select').setValue('30')
  await flushPromises()
  expect(api.statsOverview).toHaveBeenCalledTimes(2)
  await page.get('header button').trigger('click')
  expect(page.text()).not.toContain('$1.234567')
  page.unmount()
})

it('creates a key for its account and filters request history by key', async () => {
  const auth = useAuthStore()
  auth.token = 'test'
  auth.user = {role:'account',account_id:7,username:'customer'}
  const page = mount(Usage)
  await flushPromises()
  expect(page.text()).toContain('sample-model')
  expect(page.text()).toContain('req_sample')
  const menu=page.findAll('.tabs button')
  expect(menu.map(b=>b.text())).toEqual(['首页','模型广场','接入指南','账户概览','我的 API Key','请求明细','用量统计','消费账单','充值 / 兑换码','个人设置'])
  await menu[7].trigger('click')
  await flushPromises()
  expect(api.accountLedger).toHaveBeenCalledWith(7,{page:1,page_size:20})
  await menu[4].trigger('click')
  const dialog = page.get('dialog')
  Object.defineProperty(dialog.element,'showModal',{value:vi.fn()})
  await page.get('article .action').trigger('click')
  await dialog.get('input').setValue('Desktop')
  await dialog.get('form').trigger('submit')
  await flushPromises()
  expect(api.createKey).toHaveBeenCalledWith({account_id:7,name:'Desktop'})
  expect(dialog.get('textarea').element.value).toBe('example-once')
  expect(dialog.get('[aria-label="导入目标"]').text()).toBe('Claude Code')
  expect(dialog.get('.cc button').attributes('disabled')).toBeUndefined()
  await dialog.trigger('close')
  expect(page.find('textarea').exists()).toBe(false)
  await page.get('tbody button:nth-child(2)').trigger('click')
  await flushPromises()
  expect(dialog.text()).toContain('demo…1234')
  expect(dialog.find('input').exists()).toBe(false)
  expect(dialog.get('.cc button').attributes('disabled')).toBeUndefined()
  expect(page.text()).toContain('demo…1234')
  await page.get('td button').trigger('click')
  await flushPromises()
  expect(api.listLogs).toHaveBeenLastCalledWith(expect.objectContaining({account_id:7,api_key_id:9,page:1}))
  page.unmount()
})

it('redeems once and displays the resulting wallet and ledger number',async()=>{
  const auth=useAuthStore()
  auth.token='test'
  auth.user={role:'account',account_id:7,username:'customer'}
  const page=mount(Usage)
  await flushPromises()
  await page.findAll('.tabs button')[8].trigger('click')
  await page.get('.redeem input').setValue('FY-'+'A'.repeat(32))
  await page.get('.redeem').trigger('submit')
  await flushPromises()
  expect(api.redeem).toHaveBeenCalledTimes(1)
  expect(page.text()).toContain('$11.234567')
  expect(page.text()).toContain('流水 #88')
  expect((page.get('.redeem input').element as HTMLInputElement).value).toBe('')
  page.unmount()
})

it('requires email only on the signup form',async()=>{
  const page=mount(Usage)
  await flushPromises()
  expect(page.find('input[type=email]').exists()).toBe(false)
  await page.get('.switch').trigger('click')
  expect(page.get('input[type=email]').attributes('required')).toBeDefined()
  await page.get('.switch').trigger('click')
  expect(page.find('input[type=email]').exists()).toBe(false)
  page.unmount()
})

it('switches public protocol examples without fetching customer data',async()=>{
  const page=mount(Usage)
  await flushPromises()
  const tabs=page.findAll('.choices button')
  for(const [i,path] of ['chat/completions','responses','messages'].entries()){
    await tabs[i].trigger('click')
    expect(page.get('pre').text()).toContain('$BASE_URL/'+path)
  }
  expect(api.listKeys).not.toHaveBeenCalled()
  page.unmount()
})
it('hides registration when unavailable',async()=>{
  vi.mocked(api.registration).mockResolvedValueOnce({enabled:false})
  const page=mount(Usage)
  await flushPromises()
  expect(page.text()).not.toContain('注册')
  page.unmount()
})
