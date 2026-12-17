import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount, flushPromises } from '@vue/test-utils'
import ModelCatalog from './ModelCatalog.vue'
import ReferencePrices from './ReferencePrices.vue'
import PriceWindows from './PriceWindows.vue'
import CustomerBill from './CustomerBill.vue'
import { api } from '../api/client'
vi.mock('../element', () => ({ElMessage:{success:vi.fn()}}))
vi.mock('../api/client', () => ({api:{
  referencePrices:vi.fn(async()=>({prices:{}})),
  saveReferencePrices:vi.fn(),
  priceWindows:vi.fn(async()=>({windows:[]})),
  savePriceWindows:vi.fn(),
  catalog:vi.fn(async()=>({base_url:'https://demo.example/v1',rate_bp:12500,items:[{
    model:"demo'chat",protocols:['Chat','Responses'],price:{In:1250000,Out:2500000,CacheRead:1,CacheWrite:1}
  }]})),
  bill:vi.fn(async()=>({request_id:'req_demo',rate_bp:12500,parts:[{label:'输出',price:2500000,tokens:2,amount:5}],charged:4}))
}}))
enableAutoUnmount(afterEach)
afterEach(()=>vi.clearAllMocks())
it('combines public families, custom categories, protocol and text filters',async()=>{
  const basic={free:true,protocols:['Chat']}
  vi.mocked(api.catalog).mockResolvedValueOnce({rate_bp:10000,items:[
    {...basic,model:'openai/GPT-6.2-sol',protocols:['Chat','Responses']},
    {...basic,model:'gpt-other'},
    {...basic,model:'claude-demo',category:'编程',logo:'data:image/png;base64,TEST'},
    {...basic,model:'my-model'}
  ]})
  const w=mount(ModelCatalog)
  await flushPromises()
  const groups=w.findAll('.categories button')
  expect(groups[2].get('img').attributes('src')).toBe('data:image/png;base64,TEST')
  const logos=w.findAll('.grid .model-name img').map(img=>img.attributes('src'))
  expect(logos[0]).toBe(logos[1])
  expect(logos[0]).not.toBe('/feiyu.svg')
  expect(logos[2]).toBe('data:image/png;base64,TEST')
  expect(logos[3]).toBe('/feiyu.svg')
  expect(groups.map(b=>b.text())).toEqual(['全部 4','GPT 2','编程 1','其他 1'])
  await groups[1].trigger('click')
  expect(w.findAll('.grid section')).toHaveLength(2)
  await w.get('select').setValue('Responses')
  expect(groups[1].text()).toBe('GPT 1')
  expect(w.findAll('.grid section')).toHaveLength(1)
  await w.get('input').setValue('编程')
  expect(w.text()).toContain('没有符合条件')
  await w.get('p button').trigger('click')
  expect(w.findAll('.grid section')).toHaveLength(4)
  await groups[2].trigger('click')
  expect(w.get('.grid').text()).toContain('claude-demo')
  expect(w.get('.grid').text()).not.toContain('gpt-other')
})
it('validates overnight prices and saves four independent units',async()=>{
  const w=mount(PriceWindows,{global:{stubs:{ElButton:true,ElDialog:true}}})
  const vm=w.vm as any
  await vm.open({id:19,public_name:'demo'})
  const values=['0.12','1.8','0.045','0.3']
  vm.rows=[{start:'23:00',end:'07:00',values},{start:'06:59',end:'11:00',values}]
  await vm.save()
  expect(vm.error).toContain('重叠')
  expect(api.savePriceWindows).not.toHaveBeenCalled()
  vm.rows.pop()
  await vm.save()
  expect(api.savePriceWindows).toHaveBeenCalledWith(19,[{start:'23:00',end:'07:00',price:{In:120000,Out:1800000,CacheRead:45000,CacheWrite:300000}}])
})
it('shows the active period, regular prices and official discount',async()=>{
  const price={In:100000,Out:200000,CacheRead:500000,CacheWrite:100000}
  vi.mocked(api.catalog).mockResolvedValueOnce({rate_bp:10000,items:[{
    model:'demo',protocols:['Chat'],price,reference_price:{In:500000},regular_price:{...price,In:300000},
    windows:[{start:'23:00',end:'07:00',price}],period:'23:00–07:00'
  }]})
  const w=mount(ModelCatalog)
  await flushPromises()
  expect(w.get('.current').text()).toContain('23:00–07:00')
  expect(w.get('details').text()).toContain('$0.30')
  expect(w.get('.reference').text()).toBe('官方价 $0.50')
  expect(w.get('.saving').text()).toBe('2 折')
})
it('compares effective prices independently and never advertises a premium as a discount',async()=>{
  const price={In:100000,Out:200000,CacheRead:500000,CacheWrite:100000}
  vi.mocked(api.catalog).mockResolvedValueOnce({rate_bp:12500,items:[
    {model:'demo',protocols:['Chat'],price,max_price:{...price,In:150000},
      reference_price:{In:500000,Out:1000000,CacheRead:300000,CacheWrite:0}}
  ]})
  const w=mount(ModelCatalog)
  await flushPromises()
  expect(w.findAll('.comparison').map(el=>el.text())).toEqual(['2–3 折','2 折','高于官方价'])
  expect(w.findAll('.saving')).toHaveLength(2)
  expect(w.findAll('dd')[3].text()).toBe('$0.10')
})
it('stages CSV atomically and saves only changed reference prices in micro USD',async()=>{
  const w=mount(ReferencePrices,{props:{bindings:[{id:7,public_name:'demo'},{id:8,public_name:'other'}]},
    global:{stubs:{ElButton:true,ElDialog:true}}})
  const vm=w.vm as any
  await vm.open()
  const upload=(lines:string)=>vm.importFile({target:{files:[{text:async()=>'公开模型,输入,输出,缓存读取,缓存写入\n'+lines}]}})
  await upload('demo,1,2,,\nmissing,1,2,,')
  expect(vm.edits).toHaveLength(0)
  await upload('demo,-1,2,,')
  expect(vm.edits).toHaveLength(0)
  await upload('"demo",0.5,1,,0.000001')
  expect(api.saveReferencePrices).not.toHaveBeenCalled()
  await vm.save()
  expect(api.saveReferencePrices).toHaveBeenCalledWith([{id:7,model:'demo',price:{In:500000,Out:1000000,CacheRead:0,CacheWrite:1}}])
})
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
  expect(w.text()).not.toContain('账户倍率')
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
