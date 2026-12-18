import axios from 'axios'
import { ElMessage } from '../element'

export const http = axios.create({ baseURL: '/api/v1', timeout: 60000 })

export function getToken(): string {
  return sessionStorage.getItem('modles_token') || ''
}

http.interceptors.request.use((cfg) => {
  const t = getToken()
  if (t && !['/auth/login','/auth/entry','/auth/register'].includes(cfg.url || '')) cfg.headers.Authorization = `Bearer ${t}`
  return cfg
})

http.interceptors.response.use(
  (resp) => resp.data,
  (err) => {
    const status = err?.response?.status
    const msg = err?.response?.data?.error?.message || err.message || '请求失败'
    if (['/auth/login','/auth/register','/auth/entry'].includes(err.config?.url)) {
      return Promise.reject(new Error(msg))
    }
    if (status === 401) {
      const token = getToken()
      if (token && err.config?.headers?.Authorization === 'Bearer ' + token) {
        sessionStorage.removeItem('modles_token')
        sessionStorage.removeItem('modles_user')
        window.dispatchEvent(new Event('relaygo:expired'))
        if (!location.hash.startsWith('#/usage')) location.hash = '#/login'
      }
    } else {
      ElMessage.error(msg)
    }
    return Promise.reject(new Error(msg))
  },
)

// ---------- 统一的小工具，方便各页面调用 ----------
export type LocalAccount = {name:string;provider:string;email:string;status:string;disabled:boolean;unavailable:boolean;mutable:boolean;quota?:boolean}
export type LocalQuota = {checked:number;plan?:string;credits?:string;windows:{label:string;remaining:number;reset?:number}[]}
export type LocalFlow = {session:string;url:string;user_code:string;expires_in:number}
export type LocalAccounts = {configured:boolean;version?:'v8'|'v0';items?:LocalAccount[]}
export type FlowStatus = {status:'wait'|'ok'|'error'}
export const api = {
  localAccounts: () => http.get('/cliproxy/accounts') as Promise<LocalAccounts>,
  localQuota: (name:string) => http.post('/cliproxy/quota',{name}) as Promise<LocalQuota>,
  localStart: (provider:string) => http.post('/cliproxy/start',{provider}) as Promise<LocalFlow>,
  localFlow: (action:'poll'|'callback'|'cancel',session:string,callback?:string) =>
    http.post('/cliproxy/'+action,{session,callback}) as Promise<FlowStatus>,
  localStatus: (name:string,disabled:boolean) => http.post('/cliproxy/status',{name,disabled}),
  localDelete: (name:string) => http.post('/cliproxy/delete',{name}),
  issueVouchers: (amount:string,count:number,days:number) => http.post('/vouchers',{amount,count,days}) as Promise<any>,
  vouchers: (page:number) => http.get('/vouchers',{params:{page}}) as Promise<any>,
  voidVoucher: (id:number) => http.post('/vouchers/'+id+'/void'),
  redeem: (code:string) => http.post('/redeem',{code}) as Promise<any>,
  catalog: (params?: any) => http.get('/catalog', { params }) as Promise<any>,
  announcement: () => http.get('/announcement') as Promise<any>,
  publishAnnouncement: (body:{published:boolean;title?:string;body?:string}) => http.put('/announcement',body),
  readAnnouncement: (revision:number) => http.post('/announcement/read',{revision}) as Promise<any>,
  bill: (id: number) => http.get('/bills/' + id) as Promise<any>,
  profit: (params?: any) => http.get('/profit', { params }) as Promise<any>,
  pricingGroups: () => http.get('/pricing-groups') as Promise<any>,
  setPricing: (body: any, params?: any) => http.post('/pricing-groups', body, { params }) as Promise<any>,
  probeModel: (id: number, body: any) => http.post('/site-models/' + id + '/probe', body) as Promise<any>,
  registration: () => http.get('/auth/registration') as Promise<{enabled:boolean}>,
  register: (username:string,email:string,password:string) => http.post('/auth/register',{username,email,password}),
  checkEntry: (entry: string) => http.post('/auth/entry', {entry}) as Promise<{valid:boolean}>,
  login: (username: string, password: string, entry?: string) =>
    http.post('/auth/login', { username, password, entry }) as Promise<any>,
  me: () => http.get('/auth/me') as Promise<any>,
  changePassword: (old_password: string, new_password: string) =>
    http.post('/auth/password', { old_password, new_password }) as Promise<any>,

  listAccounts: (params?: any) => http.get('/accounts', { params }) as Promise<any>,
  createAccount: (body: any) => http.post('/accounts', body) as Promise<any>,
  updateAccount: (id: number, body: any) => http.put(`/accounts/${id}`, body) as Promise<any>,
  deleteAccount: (id: number) => http.delete(`/accounts/${id}`) as Promise<any>,

  listUsers: () => http.get('/users') as Promise<any>,
  createUser: (body: any) => http.post('/users', body) as Promise<any>,
  updateUser: (id: number, body: any) => http.put(`/users/${id}`, body) as Promise<any>,
  deleteUser: (id: number) => http.delete(`/users/${id}`) as Promise<any>,

  previewBalance: (script:string,sample:unknown) => http.post('/site-balances/preview',{script,sample}) as Promise<any>,
  siteBalances: () => http.get('/site-balances') as Promise<any>,
  saveBalance: (id:number,config:any) => http.put('/sites/'+id+'/balance',{config}),
  testBalance: (id:number,config:any,sample?:unknown) => http.post('/sites/'+id+'/balance/test',{config,sample}) as Promise<any>,
  refreshBalance: (id:number) => http.post('/sites/'+id+'/balance/refresh'),
  balanceHistory: (id:number) => http.get('/sites/'+id+'/balance/history') as Promise<any>,
  listSites: () => http.get('/sites') as Promise<any>,
  createSite: (body: any) => http.post('/sites', body) as Promise<any>,
  updateSite: (id: number, body: any) => http.put(`/sites/${id}`, body) as Promise<any>,
  deleteSite: (id: number) => http.delete(`/sites/${id}`) as Promise<any>,
  testSite: (id: number) => http.post(`/sites/${id}/test`) as Promise<any>,
  syncSiteModels: (id: number) => http.post(`/sites/${id}/sync-models`) as Promise<any>,

  listSiteModels: (params?: any) => http.get('/site-models', { params }) as Promise<any>,
  createSiteModel: (body: any) => http.post('/site-models', body) as Promise<any>,
  updateSiteModel: (id: number, body: any) => http.put(`/site-models/${id}`, body) as Promise<any>,
  deleteSiteModel: (id: number) => http.delete(`/site-models/${id}`) as Promise<any>,

  listBindings: () => http.get('/bindings') as Promise<any>,
  referencePrices: () => http.get('/reference-prices') as Promise<any>,
  priceWindows: (id:number) => http.get('/bindings/'+id+'/price-windows') as Promise<any>,
  savePriceWindows: (id:number,windows:unknown[]) => http.put('/bindings/'+id+'/price-windows',{windows}),
  saveReferencePrices: (items: unknown[]) => http.post('/reference-prices', { items }),
  modelHealth: () => http.get('/model-health') as Promise<any>,
  createBinding: (body: any) => http.post('/bindings', body) as Promise<any>,
  updateBinding: (id: number, body: any) => http.put(`/bindings/${id}`, body) as Promise<any>,
  deleteBinding: (id: number) => http.delete(`/bindings/${id}`) as Promise<any>,
  createTarget: (bid: number, body: any) => http.post(`/bindings/${bid}/targets`, body) as Promise<any>,
  updateTarget: (bid: number, tid: number, body: any) => http.put(`/bindings/${bid}/targets/${tid}`, body) as Promise<any>,
  deleteTarget: (bid: number, tid: number) => http.delete(`/bindings/${bid}/targets/${tid}`) as Promise<any>,

  listKeys: (params?: any) => http.get('/keys', { params }) as Promise<any>,
  createKey: (body: any) => http.post('/keys', body) as Promise<any>,
  switchCredential: (id:number) => http.post(`/keys/${id}/cc-switch`) as Promise<{credential:string}>,
  updateKey: (id: number, body: any) => http.put(`/keys/${id}`, body) as Promise<any>,
  deleteKey: (id: number) => http.delete(`/keys/${id}`) as Promise<any>,
  topUpAccount: (id: number, body: any) => http.post(`/accounts/${id}/topup`, body) as Promise<any>,
  accountLedger: (id: number, params?: any) => http.get(`/accounts/${id}/ledger`, { params }) as Promise<any>,

  listBudgets: () => http.get('/budgets') as Promise<any>,
  createBudget: (body: any) => http.post('/budgets', body) as Promise<any>,
  updateBudget: (id: number, body: any) => http.put(`/budgets/${id}`, body) as Promise<any>,
  deleteBudget: (id: number) => http.delete(`/budgets/${id}`) as Promise<any>,

  listLogs: (params?: any) => http.get('/logs', { params }) as Promise<any>,
  getLog: (id: number) => http.get(`/logs/${id}`) as Promise<any>,

  statsOverview: (params?: any) => http.get('/stats/overview', { params }) as Promise<any>,
  statsTimeseries: (params?: any) => http.get('/stats/timeseries', { params }) as Promise<any>,
  statsBreakdown: (params?: any) => http.get('/stats/breakdown', { params }) as Promise<any>,

  listAuditLogs: (params?: any) => http.get('/audit-logs', { params }) as Promise<any>,
}
