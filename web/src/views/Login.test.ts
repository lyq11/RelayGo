import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ replace:push }) }))

const warnMsg = vi.fn()
vi.mock('../element', () => ({
  ElMessage: { warning: (...a: any[]) => warnMsg(...a), error: vi.fn(), success: vi.fn() },
  ElMessageBox: { confirm: vi.fn() },
  ElLoading: {},
  provideGlobalConfig: vi.fn(),
  zhCn: {},
}))

const loginMock = vi.fn()
vi.mock('../api/client', () => ({ api: { login: (...a: any[]) => loginMock(...a), me: vi.fn() } }))

import Login from './Login.vue'

enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  push.mockReset()
  loginMock.mockReset()
  warnMsg.mockReset()
})

function clickLogin(w: any) {
  const btn = w.findAll('button').find((b) => b.text().includes('登录'))
  return btn!.trigger('click')
}

describe('Login 页面', () => {
  it('渲染用户名、密码输入与登录按钮', () => {
    const w = mount(Login,{props:{entry:'example'}})
    expect(w.findAll('input').length).toBe(2)
    expect(w.text()).toContain('登录')
    // 回归保护：el-form-item 是"子组件"，按需解析必须能解析到（否则会渲染成裸 <el-form-item> 标签）
    expect(w.html()).not.toContain('<el-form-item')
    expect(w.find('.el-form-item').exists()).toBe(true)
    expect(w.find('.el-input').exists()).toBe(true)
  })

  it('空表单提交只提示，不调用登录接口', async () => {
    const w = mount(Login,{props:{entry:'example'}})
    await clickLogin(w)
    expect(warnMsg).toHaveBeenCalledWith('请输入用户名和密码')
    expect(loginMock).not.toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
  })

  it('填了用户名但没填密码也不提交', async () => {
    const w = mount(Login,{props:{entry:'example'}})
    await w.findAll('input')[0].setValue('admin')
    await clickLogin(w)
    expect(warnMsg).toHaveBeenCalledWith('请输入用户名和密码')
    expect(loginMock).not.toHaveBeenCalled()
  })

  it('登录成功：调用接口、持久化 token、跳转首页', async () => {
    loginMock.mockResolvedValue({ token: 'jwt-1', user: { username: 'admin', role: 'admin' } })
    const w = mount(Login,{props:{entry:'example'}})
    const inputs = w.findAll('input')
    await inputs[0].setValue('admin')
    await inputs[1].setValue('secret-pw')
    await clickLogin(w)
    await flushPromises()
    expect(loginMock).toHaveBeenCalledWith('admin', 'secret-pw', 'example')
    expect(sessionStorage.getItem('modles_token')).toBe('jwt-1')
    expect(JSON.parse(sessionStorage.getItem('modles_user') || '{}').username).toBe('admin')
    expect(push).toHaveBeenCalledWith('/dashboard')
  })

  it('登录失败：不跳转、不写入 token', async () => {
    loginMock.mockRejectedValue(new Error('用户名或密码错误'))
    const w = mount(Login,{props:{entry:'example'}})
    const inputs = w.findAll('input')
    await inputs[0].setValue('admin')
    await inputs[1].setValue('wrong')
    await clickLogin(w)
    await flushPromises()
    expect(push).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('modles_token')).toBeNull()
  })
})
