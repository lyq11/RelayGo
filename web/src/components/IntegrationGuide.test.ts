import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import CCSwitchImport from './CCSwitchImport.vue'
import { api } from '../api/client'
import * as guide from '../utils/guide'
import { apiBase, ccSwitchLink, example } from '../utils/guide'
import IntegrationGuide from './IntegrationGuide.vue'

const model={model:"demo'chat",protocols:['Chat','Messages','Responses'],stream:true}
const props={base:'https://gateway.example/prefix/v1/',models:[model],selected:model,protocol:'Chat',busy:false,failed:false}
it('imports an existing Key on click without requesting the original secret',async()=>{
  const url=new URL(ccSwitchLink('codex',apiBase(props.base),'a&b','demo+&='))
  expect(url.protocol).toBe('ccswitch:')
  expect(url.host+url.pathname).toBe('v1/import')
  expect(url.searchParams.get('apiKey')).toBe('demo+&=')
  expect(url.searchParams.get('model')).toBe('a&b')
  vi.spyOn(api,'catalog').mockResolvedValueOnce({base_url:props.base,items:[model]})
  const issue=vi.spyOn(api,'switchCredential').mockResolvedValue({credential:'demo-only'})
  const open=vi.spyOn(guide,'openCCSwitch').mockImplementation(()=>{})
  const w=mount(CCSwitchImport,{props:{keyId:27}})
  await flushPromises()
  expect(w.find('input').exists()).toBe(false)
  expect(issue).not.toHaveBeenCalled()
  expect(w.get('.cc small').text()).toContain('/prefix/v1')
  expect(w.get('.cc button').attributes('disabled')).toBeUndefined()
  expect(w.find('a[href^="ccswitch:"]').exists()).toBe(false)
  await w.get('[aria-label="导入目标"]').setValue('claude')
  expect(w.get('.cc small').text()).not.toContain('/v1')
  await w.get('.cc button').trigger('click')
  await flushPromises()
  expect(issue).toHaveBeenCalledWith(27)
  expect(open).toHaveBeenCalledWith(ccSwitchLink('claude','https://gateway.example/prefix',model.model,'demo-only'))
  expect(w.html()).not.toContain('demo-only')
  issue.mockRejectedValueOnce(new Error('disabled'))
  await w.get('.cc button').trigger('click')
  await flushPromises()
  expect(open).toHaveBeenCalledTimes(1)
  expect(w.get('[role=alert]').text()).toContain('导入失败')
  vi.restoreAllMocks()
})
it('preserves the proxy prefix and avoids doubled version paths',()=>{
  expect(apiBase('https://gateway.example/')).toBe('https://gateway.example/v1')
  expect(apiBase(props.base)).toBe('https://gateway.example/prefix/v1')
  for(const url of ['','/v1','https://user:pass@host','https://host/v1/responses','https://host?key=123']){
    expect(apiBase(url)).toBe('')
  }
})
it('quotes model names, switches streaming and uses matching SDK paths',async()=>{
  const w=mount(IntegrationGuide,{props})
  expect(w.get('pre').text()).toContain("demo'\\''chat")
  await w.get('input[type=checkbox]').setValue(true)
  expect(w.get('pre').text()).toContain('"stream":true')
  await w.setProps({protocol:'Messages'})
  expect(w.get('pre').text()).toContain('x-api-key')
  await w.findAll('.panel button')[1].trigger('click')
  expect(w.get('pre').text()).toContain('client.messages.create')
  expect(w.get('pre').text()).toContain('base_url="https://gateway.example/prefix"')
  await w.setProps({protocol:'Responses'})
  expect(w.get('pre').text()).toContain('result.output_text')
  await w.findAll('.panel button')[2].trigger('click')
  expect(w.get('pre').text()).toContain('/v1/responses')
  expect(w.get('pre').text()).not.toContain('"stream":true')
  await w.get('[aria-label="终端"]').setValue('PowerShell 7.1+')
  expect(w.text()).toContain('Invoke-RestMethod')
  expect(example('',model.model,'Messages','PowerShell',false)).toContain("demo''chat")
})
it('limits client instructions to supported protocols and handles missing configuration',async()=>{
  const w=mount(IntegrationGuide,{props:{...props,base:''}})
  expect(w.get('pre').text()).toContain('$RELAYGO_BASE_URL/')
  await w.get('[aria-label="网关地址"]').setValue('https://gateway.example')
  await w.findAll('.pages button')[1].trigger('click')
  expect(w.text()).toContain('base_url = "https://gateway.example/v1"')
  expect(w.text()).toContain("ANTHROPIC_BASE_URL='https://gateway.example'")
  await w.setProps({selected:{...model,protocols:['Chat']}})
  expect(w.findAll('pre')).toHaveLength(0)
  await w.setProps({models:[],selected:undefined,failed:true})
  expect(w.text()).toContain('模型读取失败')
  await w.findAll('.pages button')[2].trigger('click')
  expect(w.text()).toContain('X-Request-Id')
})
