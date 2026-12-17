import { defineStore } from 'pinia'
import { api } from '../api/client'

function restoreUser() {
  try {
    return JSON.parse(sessionStorage.getItem('modles_user') || 'null')
  } catch {
    sessionStorage.removeItem('modles_user')
    sessionStorage.removeItem('modles_token')
    return null
  }
}

export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: restoreUser(),
    token: sessionStorage.getItem('modles_token') || '',
  }),
  getters: {
    isLoggedIn: (s) => !!s.token && !!s.user,
    isAdmin: (s) => s.user?.role === 'admin',
    accountId: (s): number | null => s.user?.account_id ?? null,
  },
  actions: {
    async login(username: string, password: string, entry?: string) {
      const res = entry ? await api.login(username, password, entry) : await api.login(username, password)
      this.token = res.token
      this.user = res.user
      sessionStorage.setItem('modles_token', res.token)
      sessionStorage.setItem('modles_user', JSON.stringify(res.user))
    },
    async refresh() {
      const token = this.token
      const res: any = await api.me()
      if (token !== this.token) return
      this.user = res.user
      sessionStorage.setItem('modles_user', JSON.stringify(res.user))
    },
    logout() {
      this.token = ''
      this.user = null
      sessionStorage.removeItem('modles_token')
      sessionStorage.removeItem('modles_user')
    },
  },
})
