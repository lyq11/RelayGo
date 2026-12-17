import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount, flushPromises } from '@vue/test-utils'
import ModelCatalog from './ModelCatalog.vue'
import CustomerBill from './CustomerBill.vue'
import { api } from '../api/client'
vi.mock('../element', () => ({ElMessage:{success:vi.fn()}}))
vi.mock('../api/client', () => ({api:{
  catalog:vi.fn(async()=>({base_url:'https://demo.example/v1',rate_bp:12500,items:[{
    model:"demo'chat",protocols:['Chat','Responses'],price:{In:1250000,Out:2500000,CacheRead:1,CacheWrite:1}
  }]})),
  bill:vi.fn(async()=>({request_id:'req_demo',rate_bp:12500,parts:[{label:'输出',price:2500000,tokens:2,amount:5}],charged:4}))
}}))
enableAutoUnmount(afterEach)
afterEach(()=>vi.clearAllMocks())
it('shows one public model and ranges only for variable prices',async()=>{
  const price={In:100000,Out:200000,CacheRead:500000,CacheWrite:100000}
  vi.mocked(api.catalog).mockResolvedValueOnce({rate_bp:10000,base_url:'/v1',items:[
    {model:'gpt-6.2-sol',protocols:['Chat','Messages','Responses'],price,max_price:{...price,In:150000}}
  ]})
  const w=mount(ModelCatalog)
  await flushPromises()
  expect(w.findAll('.grid section')).toHaveLength(1)
  expect(w.findAll('dd').map(d=>d.text())).toEqual(['$0.10 – $0.15','$0.20','$0.50','$0.10'])
  await w.setProps({guideOnly:true})
  expect(w.findAll('[aria-label="选择模型"] option')).toHaveLength(1)
  expect(w.get('pre').text()).toContain('"model":"gpt-6.2-sol"')
})
it('shows effective prices and generates a quoted Responses example', async()=>{
  const w=mount(ModelCatalog,{props:{account:7}})
  await flushPromises()
  expect(api.catalog).toHaveBeenCalledWith({account_id:7})
  expect(w.text()).toContain('1.25×')
  expect(w.text()).toContain('$1.25')
  await w.get('.grid section > button').trigger('click')
  expect(w.emitted('guide')).toHaveLength(1)
  await w.setProps({guideOnly:true})
  await w.get('[aria-label="接入协议"]').setValue('Responses')
  expect(w.get('pre').text()).toContain('/v1/responses')
  expect(w.get('pre').text()).toContain('"input"')
  expect(w.get('pre').text()).not.toContain('"messages"')
  await w.setProps({guideOnly:false})
  await w.get('input').setValue('missing')
  expect(w.text()).toContain('没有符合条件的模型')
})
it('shows historical itemized charges and the shortfall, without administrator cost',async()=>{
  const w=mount(CustomerBill,{props:{id:12}})
  Object.defineProperty(w.get('dialog').element,'showModal',{value:vi.fn()})
  await w.get('button').trigger('click')
  await flushPromises()
  expect(api.bill).toHaveBeenCalledWith(12)
  expect(w.text()).toContain('未收取 $0.000001')
  expect(w.text()).toContain('实际扣费 $0.000004')
  expect(w.text()).not.toContain('管理员可见')
})
