import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const loginMock = vi.fn()
const meMock = vi.fn()
vi.mock('../api/client', () => ({ api: { login: (...a: any[]) => loginMock(...a), me: () => meMock() } }))

import { useAuthStore } from './auth'

beforeEach(() => {
  sessionStorage.clear()
  setActivePinia(createPinia())
  loginMock.mockReset()
  meMock.mockReset()
})

describe('auth store', () => {
  it('初始状态从 sessionStorage 恢复', () => {
    sessionStorage.setItem('modles_token', 't-1')
    sessionStorage.setItem('modles_user', JSON.stringify({ username: 'admin', role: 'admin' }))
    setActivePinia(createPinia())
    const s = useAuthStore()
    expect(s.isLoggedIn).toBe(true)
    expect(s.isAdmin).toBe(true)
  })

  it('未登录时 isLoggedIn=false, isAdmin=false', () => {
    const s = useAuthStore()
    expect(s.isLoggedIn).toBe(false)
    expect(s.isAdmin).toBe(false)
    expect(s.accountId).toBeNull()
  })

  it('login 成功后写入 token / user 并持久化', async () => {
    loginMock.mockResolvedValue({ token: 'jwt-abc', user: { username: 'alice', role: 'account', account_id: 9 } })
    const s = useAuthStore()
    await s.login('alice', 'pw')
    expect(loginMock).toHaveBeenCalledWith('alice', 'pw')
    expect(s.token).toBe('jwt-abc')
    expect(s.isLoggedIn).toBe(true)
    expect(s.isAdmin).toBe(false)
    expect(s.accountId).toBe(9)
    expect(sessionStorage.getItem('modles_token')).toBe('jwt-abc')
    expect(JSON.parse(sessionStorage.getItem('modles_user') || '{}').username).toBe('alice')
  })

  it('login 失败时保持未登录状态', async () => {
    loginMock.mockRejectedValue(new Error('用户名或密码错误'))
    const s = useAuthStore()
    await expect(s.login('a', 'b')).rejects.toThrow('用户名或密码错误')
    expect(s.isLoggedIn).toBe(false)
    expect(sessionStorage.getItem('modles_token')).toBeNull()
  })

  it('refresh 用 /auth/me 更新用户信息', async () => {
    sessionStorage.setItem('modles_token', 't-1')
    setActivePinia(createPinia())
    meMock.mockResolvedValue({ user: { username: 'admin', role: 'admin', account_id: null } })
    const s = useAuthStore()
    await s.refresh()
    expect(s.isAdmin).toBe(true)
    expect(JSON.parse(sessionStorage.getItem('modles_user') || '{}').role).toBe('admin')
  })

  it('logout 清空状态与本地存储', async () => {
    loginMock.mockResolvedValue({ token: 'jwt', user: { username: 'u', role: 'admin' } })
    const s = useAuthStore()
    await s.login('u', 'p')
    s.logout()
    expect(s.token).toBe('')
    expect(s.user).toBeNull()
    expect(s.isLoggedIn).toBe(false)
    expect(sessionStorage.getItem('modles_token')).toBeNull()
    expect(sessionStorage.getItem('modles_user')).toBeNull()
  })
})
