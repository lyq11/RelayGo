import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import PortalAnnouncement from './PortalAnnouncement.vue'
import { api } from '../api/client'
vi.mock('../api/client',()=>({api:{announcement:vi.fn(),readAnnouncement:vi.fn()}}))
const current={revision:2,published:true,read:false,title:'分时定价',body:'按请求开始时间结算'}
const prototype=HTMLDialogElement.prototype
const descriptors=Object.getOwnPropertyDescriptors(prototype)
afterEach(()=>{
  for(const name of ['showModal','close'] as const){
    if(descriptors[name])Object.defineProperty(prototype,name,descriptors[name])
    else Reflect.deleteProperty(prototype,name)
  }
})

it('requires initial confirmation and allows reopening the read notice',async()=>{
  const show=vi.fn(),close=vi.fn()
  Object.assign(prototype,{showModal:show,close})
  vi.mocked(api.announcement).mockResolvedValueOnce(current).mockResolvedValue({...current,read:true})
  vi.mocked(api.readAnnouncement).mockResolvedValue({...current,read:true})
  const wrapper=mount(PortalAnnouncement,{props:{market:false}})
  await flushPromises()
  expect(show).toHaveBeenCalledOnce()
  expect(wrapper.get('dialog').element.dispatchEvent(new Event('cancel',{cancelable:true}))).toBe(false)
  await wrapper.get('dialog button').trigger('click')
  await flushPromises()
  expect(api.readAnnouncement).toHaveBeenCalledWith(2)
  expect(close).toHaveBeenCalledOnce()
  wrapper.unmount()
  const again=mount(PortalAnnouncement,{props:{market:true}})
  await flushPromises()
  expect(show).toHaveBeenCalledOnce()
  await again.get('.announcement').trigger('click')
  expect(show).toHaveBeenCalledTimes(2)
  again.unmount()
})
