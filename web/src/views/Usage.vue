<template>
  <Landing v-if="!auth.isLoggedIn" :can-register="canRegister" :busy="busy" :error="loginError"
     :open-on-load="router?.currentRoute.value.name==='usage'" v-model:registering="registering"
     v-model:username="name" v-model:password="password" v-model:email="email"
     @clear="loginError='';password=''" @submit="login" />
  <div v-else class="portal">
    <header><b><img src="/feiyu.svg" width="34" height="34" alt="">飞鱼 API</b>
      <nav v-if="auth.isLoggedIn">
        <a v-if="auth.isAdmin" href="#/dashboard">返回控制台</a>
        <button @click="logout">退出登录</button>
      </nav>
    </header>
    <main>
      <aside class="tabs" aria-label="客户导航">
        <template v-for="(item,i) in tabs" :key="item">
          <small v-if="i===0 || i===3 || i===7">{{ i===0?'探索':i===3?'工作台':'账户' }}</small>
          <button :aria-pressed="tab===item" @click="tab=item"><component :is="icons[i]" />{{ item }}</button>
        </template>
      </aside>
      <div class="workspace">
      <section class="top">
        <div><small>{{ auth.user?.username }} · {{ auth.isAdmin ? '管理员预览' : '客户中心' }}</small><h1>{{ tab }}</h1></div>
        <nav>
          <select v-if="auth.isAdmin" aria-label="预览账户" v-model="account" :disabled="busy" @change="load">
            <option v-for="a in accounts" :key="a.id" :value="a.id">{{ a.name }}</option>
          </select>
          <select v-if="period" aria-label="查询周期"  v-model="days" :disabled="busy" @change="load">
            <option :value="1">今天</option><option :value="7">近 7 天</option><option :value="30">近 30 天</option>
          </select>
          <button :disabled="busy" @click="initialize">刷新</button>
        </nav>
      </section>
      <PortalAnnouncement :key="auth.user?.id || auth.user?.username" :market="tab==='模型广场'" />
      <p v-if="busy" role="status">正在查询…</p>
      <p v-else-if="error" role="alert">{{ error }}</p>
      <template v-else-if="totals">
        <article v-if="tab==='首页'" class="hero">
          <small>飞鱼 API</small>
          <h2>从这里开始调用模型</h2>
          <p>查看模型价格，创建密钥，再复制对应协议的请求示例。</p>
          <nav><button class="action" @click="tab='模型广场'">浏览模型 →</button><button @click="tab='接入指南'">查看接入指南</button></nav>
        </article>
        <section v-if="period" class="cards">
          <article class="balance">当前可用余额<strong>{{ fmtUSD(balance) }}</strong><span>美元 · 不含冻结金额</span></article>
          <article>期间扣费<strong>{{ fmtUSD(totals.charged_micro) }}</strong><span>{{ start }} 至 {{ end }}</span></article>
          <article>请求次数<strong>{{ fmtInt(totals.requests) }}</strong><span>成功 {{ fmtInt(totals.requests - totals.errors) }} · 失败 {{ fmtInt(totals.errors) }}</span></article>
          <article>Token 总量<strong>{{ fmtInt(totals.total_tokens) }}</strong><span>缓存命中 {{ fmtInt(totals.cached_tokens) }}</span></article>
        </section>
        <article v-if="tab==='账户概览'">
          <h2>{{ auth.user?.account_name || auth.user?.username }}</h2>
          <p>账户 ID · {{ account }}　 API Key · {{ keys.length }} 把</p>
          <nav><button @click="tab='我的 API Key'">管理密钥</button><button @click="tab='消费账单'">查看资金变动</button></nav>
        </article>
        <article v-else-if="tab==='首页'||tab==='请求明细'">
          <div class="top">
            <h2>请求明细 · {{ fmtInt(logCount) }} 次</h2>
            <nav>
              <select v-model="keyId" aria-label="按 API Key 筛选" @change="fetchLogs(1)">
                <option :value="0">全部 API Key</option>
                <option v-for="k in keys" :key="k.id" :value="k.id">{{ k.name }} · {{ k.key_last4 }}</option>
              </select>
              <select v-model="status" aria-label="请求状态" @change="fetchLogs(1)">
                <option value="">全部状态</option><option value="success">成功</option><option value="error">失败</option>
              </select>
            </nav>
          </div>
          <p v-if="logsBusy">正在查询请求记录…</p>
          <p v-else-if="logsError" role="alert">明细加载失败。<button @click="fetchLogs(1)">重试</button></p>
          <div v-else-if="logs.length" class="scroll">
            <table><thead><tr><th>请求时间</th><th>模型 / 接口</th><th>API Key</th><th>状态</th><th>输入 / 输出 Token</th><th>耗时</th><th>扣费</th></tr></thead>
              <tbody><tr v-for="log in logs" :key="log.id">
                <td>{{ fmtTime(log.created_at) }}<details><summary>请求 ID</summary><code>{{ log.request_id }}</code></details></td>
                <td>{{ log.requested_model || '—' }}<span>{{ log.endpoint }}{{ log.stream ? ' · 流式' : '' }}</span></td>
                <td>{{ log.key_name || '#' + log.api_key_id }}</td>
                <td><em :class="{bad:log.status_code >= 400 || log.error_code}">{{ log.status_code }} {{ log.error_code || (log.status_code >= 400 ? '失败' : '成功') }}</em></td>
                <td>{{ fmtInt(log.prompt_tokens) }} / {{ fmtInt(log.completion_tokens) }}<span v-if="log.usage_estimated">估算</span></td>
                <td>{{ fmtMs(log.latency_ms) }}</td><td>{{ fmtUSD(log.charged_micro) }} <CustomerBill :id="log.id" /></td>
              </tr></tbody>
            </table>
          </div>
          <p v-else>当前筛选条件下没有请求。</p>
          <nav v-if="logCount > size" class="paging">
            <button :disabled="logsBusy || page<=1" @click="fetchLogs(page-1)">上一页</button>
            {{ page }} / {{ Math.ceil(logCount/size) }}
            <button :disabled="logsBusy || page*size>=logCount" @click="fetchLogs(page+1)">下一页</button>
          </nav>
        </article>
        <article v-else-if="tab==='我的 API Key'">
          <div class="top"><h2>我的 API Key</h2><button class="action" @click="openCreate">＋ 创建 API Key</button></div>
          <p>同一账户的所有 Key 共享余额与账户预算。完整密钥仅在创建时显示一次。</p>
          <div v-if="keys.length" class="scroll">
            <table><thead><tr><th>名称</th><th>密钥</th><th>状态</th><th>最近使用</th><th>操作</th></tr></thead>
              <tbody><tr v-for="k in keys" :key="k.id">
                <td>{{ k.name }}</td><td><code>{{ k.key_prefix }}…{{ k.key_last4 }}</code></td>
                <td>{{ !k.enabled ? '已停用' : k.expires_at && Date.parse(k.expires_at)<=Date.now() ? '已过期' : '已启用' }}</td>
                <td>{{ fmtTime(k.last_used_at) }}</td>
                <td><button @click="showRequests(k.id)">查看请求</button>
                  <button v-if="k.enabled && !k.admin_disabled && (!k.expires_at || Date.parse(k.expires_at)>Date.now())" @click="openImport(k)">导入 CC Switch</button>
                  <span v-if="k.admin_disabled">管理员已停用</span><button v-else :disabled="saving" @click="toggleKey(k)">{{ k.enabled ? '停用' : '启用' }}</button></td>
              </tr></tbody>
            </table>
          </div>
          <p v-else>还没有 API Key，可以创建第一把密钥。</p>
          <dialog ref="dialog" aria-labelledby="keyTitle" @close="clearSecret" @cancel="cancelDialog">
            <div v-if="importKey">
              <h2 id="keyTitle">{{ importKey.name }}</h2>
              <p>{{ importKey.key_prefix }}…{{ importKey.key_last4 }} · 导入后沿用这把 Key 的权限、限额和有效期。</p>
              <CCSwitchImport :account="account" :key-id="importKey.id" />
              <nav><button @click="dialog?.close()">关闭</button></nav>
            </div>
            <form v-else-if="!secret" @submit.prevent="createKey">
              <h2 id="keyTitle">创建 API Key</h2>
              <label>名称<input v-model.trim="keyName" required maxlength="64" placeholder="例如：桌面客户端" autocomplete="off"></label>
              <p>新 Key 使用账户余额，可调用范围受账户模型授权和限额约束。</p>
              <nav><button type="button" :disabled="saving" @click="dialog?.close()">取消</button>
              <button class="action" :disabled="saving || !keyName">{{ saving ? '创建中…' : '确认创建' }}</button></nav>
            </form>
            <div v-else>
              <h2 id="keyTitle">请保存你的 API Key</h2>
              <p>关闭后无法再次查看完整密钥。请勿将它发给他人。</p>
              <textarea aria-label="新密钥" readonly :value="secret" @focus="($event.target as HTMLTextAreaElement).select()"></textarea>
              <CCSwitchImport :secret="secret" :account="account" />
              <nav><button @click="copySecret">{{ copyLabel }}</button><button class="action" @click="dialog?.close()">我已保存</button></nav>
            </div>
          </dialog>
        </article>
        <article v-else-if="tab==='模型广场'||tab==='接入指南'">
          <ModelCatalog :account="account" :guide-only="tab==='接入指南'" @guide="tab='接入指南'" />
        </article>
        <Profile v-else-if="tab==='个人设置'" />
        <article v-else-if="tab==='消费账单'">
          <h2>账户流水 · 全部时间</h2>
          <p v-if="ledgerBusy">正在读取账单…</p>
          <p v-else-if="ledgerFailed">账单读取失败 <button @click="getLedger(ledgerPage)">重试</button></p>
          <template v-else>
            <div v-if="ledger.length" class="scroll"><table>
              <thead><tr><th>时间</th><th>类型</th><th>金额变动</th><th>变动后余额</th><th>关联请求</th></tr></thead>
              <tbody><tr v-for="row in ledger" :key="row.id"><td>{{ fmtTime(row.created_at) }}</td>
                <td>{{ reasons[row.reason] || row.reason }}<span v-if="row.reason==='topup'">流水 #{{ row.id }}</span></td><td>{{ fmtUSD(row.delta_micro) }}</td>
                <td>{{ fmtUSD(row.balance_after_micro) }}{{ row.legacy_key_snapshot?'（旧 Key）':'' }}</td><td>{{ row.ref_request_id || '—' }}</td>
              </tr></tbody>
            </table></div>
            <p v-else>暂无账户流水。</p>
            <nav v-if="ledgerCount>20" class="paging">
              <button :disabled="ledgerPage<=1" @click="getLedger(ledgerPage-1)">上一页</button>{{ ledgerPage }} / {{ Math.ceil(ledgerCount/20) }}
              <button :disabled="ledgerPage*20>=ledgerCount" @click="getLedger(ledgerPage+1)">下一页</button>
            </nav>
          </template>
        </article>
        <article v-else-if="tab==='充值 / 兑换码'">
          <h2>可用余额 {{ fmtUSD(balance) }}</h2>
          <form v-if="!auth.isAdmin" class="redeem" @submit.prevent="redeem">
            <h2>兑换码充值</h2>
            <p>兑换后将全额计入当前账户 #{{ account }}，所有 API Key 共享余额。每张码只能使用一次。</p>
            <label>兑换码<input v-model.trim="voucher" placeholder="FY-…" autocomplete="off" maxlength="35" required :disabled="redeeming" /></label>
            <button class="primary" :disabled="redeeming || !voucher">{{ redeeming?'正在入账…':'确认兑换' }}</button>
            <p v-if="receipt" role="status"><em>{{ receipt }}</em></p>
          </form>
          <p v-else>管理员预览不能使用兑换码。请用客户账号登录后兑换。</p>
          <nav><button @click="copyAccount">复制账户 ID · {{ account }}</button><button @click="tab='消费账单'">查看到账记录</button></nav>
          <p>也可以提供账户 ID 给管理员人工充值。</p>
        </article>
        <article v-else class="detail">
          <h2>每日用量</h2>
          <div v-if="points.length" class="scroll">
            <table><thead><tr><th>日期</th><th>请求数</th><th>输入 Token</th><th>输出 Token</th><th>扣费（美元）</th></tr></thead>
              <tbody><tr v-for="p in points" :key="p.bucket"><td>{{ p.bucket }}</td><td>{{ fmtInt(p.requests) }}</td>
                <td>{{ fmtInt(p.prompt_tokens) }}</td><td>{{ fmtInt(p.completion_tokens) }}</td><td>{{ fmtUSD(p.charged_micro) }}</td></tr></tbody>
            </table>
          </div>
          <p v-else>这段时间还没有调用记录。</p>
        </article>
      </template>
      </div>
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, watch } from 'vue'
import { routerKey } from 'vue-router'
import { House, Grid, Reading, DataBoard, Key, Tickets, TrendCharts, Document, Wallet, Setting } from '@element-plus/icons-vue'
import { ElMessage } from '../element'
import Landing from './Landing.vue'
import Profile from './Profile.vue'
import ModelCatalog from '../components/ModelCatalog.vue'
import CCSwitchImport from '../components/CCSwitchImport.vue'
import PortalAnnouncement from '../components/PortalAnnouncement.vue'
import CustomerBill from '../components/CustomerBill.vue'
import { onMounted, onUnmounted, ref } from 'vue'
import { useAuthStore } from '../stores/auth'
import { api } from '../api/client'
import { fmtInt, fmtUSD, fmtTime, fmtMs, copyText } from '../utils/format'

const auth = useAuthStore()
const name = ref(''), password = ref(''), error = ref('')
const busy = ref(false), days = ref(7)
const accounts = ref<{id:number;name:string}[]>([])
const account = ref<number>()
const start = ref(''), end = ref(''), balance = ref(0)
const totals = ref<Record<string,number>>()
type Point = {bucket:string;requests:number;prompt_tokens:number;completion_tokens:number;charged_micro:number}
const points = ref<Point[]>([])
let generation = 0
const tabs = ['首页','模型广场','接入指南','账户概览','我的 API Key','请求明细','用量统计','消费账单','充值 / 兑换码','个人设置']
const icons = [House,Grid,Reading,DataBoard,Key,Tickets,TrendCharts,Document,Wallet,Setting]
const paths = ['home','models','guide','overview','keys','requests','stats','billing','recharge','profile']
const router = inject(routerKey, null)
const localTab = ref(tabs[0])
const tab = computed({
  get: () => router ? tabs[paths.indexOf(String(router.currentRoute.value.query.page))] || tabs[0] : localTab.value,
  set: (value:string) => {
    localTab.value = value
    if (router) router.push({name:'usage',query:value===tabs[0]?{}:{page:paths[tabs.indexOf(value)]}})
  }
})
const period = computed(()=>['首页','账户概览','请求明细','用量统计'].includes(tab.value))
const ledger = ref<any[]>([]), ledgerPage=ref(1), ledgerCount=ref(0)
const ledgerBusy=ref(false), ledgerFailed=ref(false)
const reasons:Record<string,string>={topup:'充值',adjust:'调整',usage:'用量',refund:'退款'}
let ledgerVersion=0
async function getLedger(n:number) {
  if (!account.value) return
  const version=++ledgerVersion
  ledgerBusy.value=true
  ledgerFailed.value=false
  ledgerPage.value=n
  try {
    const data=await api.accountLedger(account.value,{page:n,page_size:20})
    if(version!==ledgerVersion) return
    ledger.value=data.items || []
    ledgerCount.value=data.total
  } catch { if(version===ledgerVersion) ledgerFailed.value=true }
  finally { if(version===ledgerVersion) ledgerBusy.value=false }
}
watch([tab,account,busy],()=>{
  ledgerVersion++
  ledger.value=[]
  if(tab.value==='消费账单' && !busy.value && account.value) getLedger(1)
})
const voucher=ref(''),receipt=ref(''),redeeming=ref(false)
watch(tab,()=>{voucher.value='';receipt.value=''})
async function redeem(){
  if(redeeming.value || !voucher.value || auth.isAdmin) return
  const current=generation
  redeeming.value=true
  receipt.value=''
  try {
    const result=await api.redeem(voucher.value)
    if(current!==generation) return
    voucher.value=''
    balance.value=result.balance_micro
    receipt.value='已到账 '+fmtUSD(result.amount_micro)+' · 流水 #'+result.ledger_id
    ElMessage.success(receipt.value)
    if(tab.value==='消费账单') getLedger(1)
  } catch { /* API 已提示错误 */ }
  finally {redeeming.value=false}
}
async function copyAccount(){
  try { await copyText(String(account.value));ElMessage.success('账户 ID 已复制') }
  catch { ElMessage.warning('请手动复制账户 ID') }
}
type KeyRow = { admin_disabled?:boolean;id:number; name:string; key_prefix:string; key_last4:string; enabled:boolean; last_used_at?:string; expires_at?:string }
type RequestRow = { id:number; request_id:string; api_key_id:number; key_name:string; created_at:string; requested_model:string; endpoint:string; stream:boolean; status_code:number; error_code:string; prompt_tokens:number; completion_tokens:number; usage_estimated:boolean; latency_ms:number; charged_micro:number }
const keys = ref<KeyRow[]>([]), logs = ref<RequestRow[]>([])
const size = 10
const logCount = ref(0), page = ref(1), keyId = ref(0), status = ref('')
const logsBusy = ref(false), logsError = ref(false), until = ref('')
const saving = ref(false), dialog = ref<HTMLDialogElement>()
const importKey=ref<KeyRow>()
function openImport(k:KeyRow){
  clearSecret()
  importKey.value=k
  dialog.value?.showModal()
}
watch(tab,clearSecret)
const keyName = ref(''), secret = ref(''), copyLabel = ref('复制密钥')
let logVersion = 0

async function fetchLogs(next: number) {
  if (!account.value) return
  const version = ++logVersion
  logsBusy.value = true
  logsError.value = false
  logs.value = []
  logCount.value = 0
  try {
    const res = await api.listLogs({
      account_id: account.value, from: start.value, to: until.value,
      api_key_id: keyId.value || undefined, status: status.value || undefined,
      page: next, page_size: size
    })
    if (version !== logVersion) return
    logs.value = res.items || []
    logCount.value = res.total
    page.value = next
  } catch {
    if (version === logVersion) logsError.value = true
  } finally {
    if (version === logVersion) logsBusy.value = false
  }
}
function showRequests(id:number) {
  keyId.value = id
  status.value = ''
  tab.value = '请求明细'
  fetchLogs(1)
}
function clearSecret() {
  importKey.value=undefined
  keyName.value = ''
  secret.value = ''
  copyLabel.value = '复制密钥'
}
function openCreate() {
  clearSecret()
  dialog.value?.showModal()
}
function cancelDialog(event:Event) {
  if (saving.value || secret.value) event.preventDefault()
}
async function copySecret() {
  try { await copyText(secret.value); copyLabel.value = '已复制' }
  catch { copyLabel.value = '请手动复制' }
}
async function createKey() {
  if (!account.value || !keyName.value || saving.value || secret.value) return
  saving.value = true
  const current = generation
  try {
    const result = await api.createKey({ account_id: account.value, name: keyName.value })
    if (current !== generation) return
    secret.value = result.key
    keys.value.unshift(result.data)
  } catch { /* 接口统一提示 */ }
  finally { saving.value = false }
}
async function toggleKey(k:KeyRow) {
  if (saving.value || (k.enabled && !window.confirm('停用后，使用这把 Key 的应用会停止调用。确定停用？'))) return
  saving.value = true
  try {
    await api.updateKey(k.id, {enabled: !k.enabled})
    k.enabled = !k.enabled
  } catch { /* 接口统一提示 */ }
  finally { saving.value = false }
}

function logout() {
  generation++
  logVersion++
  clearSecret()
  keys.value = []
  logs.value = []
  keyId.value = 0
  status.value = ''
  tab.value = tabs[0]
  voucher.value=''
  receipt.value=''
  registering.value=false
  email.value=''
  auth.logout()
  account.value = undefined
  accounts.value = []
  totals.value = undefined
  points.value = []
  balance.value = 0
  busy.value = false
}

const loginError = ref('')
const email=ref(''),registering=ref(false),canRegister=ref(false)
onMounted(async()=>{
  try{canRegister.value=(await api.registration()).enabled}catch{canRegister.value=false}
})
async function login() {
  loginError.value = ''
  if (busy.value) return
  busy.value = true
  try {
    if(registering.value){
      await api.register(name.value.trim(),email.value,password.value)
      registering.value=false
      email.value=''
      ElMessage.success('注册成功')
    }
    await auth.login(name.value.trim(), password.value)
    if (router && router.currentRoute.value.name === 'home') {
      await router.replace({name:'usage'})
    }
    await initialize()
  } catch (e) { loginError.value = e instanceof Error ? e.message : '登录失败，请重试' }
  finally { password.value = ''; busy.value = false }
}

async function initialize() {
  if (!auth.isLoggedIn) return
  busy.value = true
  const current = ++generation
  try {
    if (auth.isAdmin) {
      const res = await api.listAccounts()
      if (current !== generation) return
      accounts.value = res.items || []
      if (!accounts.value.some(a => a.id === account.value)) account.value = accounts.value[0]?.id
    } else {
      account.value = auth.accountId ?? undefined
    }
    await load()
  } catch {
    if (current === generation) { error.value = '账户加载失败，请刷新重试。'; busy.value = false }
  }
}

async function load() {
  const current = ++generation
  busy.value = true
  error.value = ''
  totals.value = undefined
  try {
    if (!account.value) { error.value = '暂无可查询的账户，请联系管理员。'; return }
    const now = new Date()
    const date = (offset:number) => {
      const d = new Date(now.getFullYear(), now.getMonth(), now.getDate()+offset)
      return [d.getFullYear(),String(d.getMonth()+1).padStart(2,'0'),String(d.getDate()).padStart(2,'0')].join('-')
    }
    start.value = date(1-days.value)
    end.value = date(0)
    until.value = date(1)
    const params = { account_id: account.value, from: start.value, to: until.value }
    const [keyList, wallet, overview, series] = await Promise.all([
      api.listKeys({account_id: account.value}),
      api.accountLedger(account.value, { page_size: 1 }),
      api.statsOverview(params), api.statsTimeseries({ ...params, interval: 'day' })
    ])
    if (generation !== current) return
    keys.value = keyList.items || []
    if (!keys.value.some(k => k.id === keyId.value)) keyId.value = 0
    fetchLogs(1)
    balance.value = wallet.balance_micro
    totals.value = overview.totals
    points.value = (series.points || []).slice().reverse()
  } catch {
    if (current === generation) error.value = '用量查询失败，请刷新重试。'
  } finally { if (current === generation) busy.value = false }
}
function expired() {
  logout()
  loginError.value = '登录已过期，请重新登录'
}
onMounted(() => {
  window.addEventListener('relaygo:expired', expired)
  return initialize()
})
onUnmounted(() => window.removeEventListener('relaygo:expired', expired))
</script>

<style scoped>
.portal{min-height:100%;background:linear-gradient(165deg,#e2f4f2,transparent 45%),#f5f8fa;color:#16344a;font-size:14px}
header,.top,nav,header b{display:flex;align-items:center;gap:12px;flex-wrap:wrap}
header,.top{justify-content:space-between}
header{background:white;padding:16px max(5%,calc((100% - 1120px)/2));border-bottom:1px solid #dbe7ec}
header b{font-size:17px;gap:8px}
main{max-width:1120px;margin:auto;padding:44px 5%}
small,a{color:#08736e;font-size:14px;font-weight:600;text-decoration:none}
h1{margin:8px 0;font-size:28px}h2{font-size:18px;margin:0 0 16px}
form,article{background:white;padding:24px;border-radius:18px;border:1px solid #dce7ea;box-shadow:0 5px 18px #16344a06}
 .portal>form{max-width:360px;margin:10vh auto;padding:36px;width:76%;box-sizing:border-box}
label{display:block;margin:22px 0 0}input,button,select{font:inherit;border:1px solid #d3e1e4;background:white;color:inherit;border-radius:9px;padding:10px 14px}
input,.primary{width:100%;margin-top:8px;box-sizing:border-box}
button,select{cursor:pointer}button:hover{border-color:#087c77}
.primary{background:#087c77;color:white;margin-top:26px;padding:13px}
.cards{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:14px;margin:24px 0}
strong,span{display:block}strong{font-size:clamp(20px,2.2vw,28px);margin:16px 0 10px;overflow-wrap:anywhere}
span,p{color:#617885;font-size:13px;line-height:1.7}
.balance{background:linear-gradient(120deg,#12354a,#076b70);color:white}.balance span{color:#c9eeed}
.scroll{overflow:auto}table{width:100%;text-align:right;border-collapse:collapse;white-space:nowrap;font-variant-numeric:tabular-nums}
td,th{padding:15px 12px;border-bottom:1px solid #edf2f3}th{background:#f4f8f9;color:#546c7b;font-weight:500}
td:first-child,th:first-child{text-align:left}
@media(max-width:920px){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}article{padding:16px}}
@media(max-width:520px){.portal>form{width:90%;padding:24px}.cards{gap:8px}article{padding:12px}main{padding-top:24px}nav{gap:6px}select{max-width:144px}}
.tabs{gap:4px;margin:0 0 14px}
.tabs button{background:transparent;border-color:transparent;font-weight:600}
.tabs button[aria-pressed=true],.action{background:#087c77;color:white}
.top h2{margin:0}
.scroll{margin-top:16px}
summary{cursor:pointer;color:#557582;font-size:12px;margin-top:5px}
em{font-style:normal;color:#08736e}
.bad{color:#b44827}
.paging{margin-top:16px;justify-content:flex-end}
button:disabled{opacity:.55;cursor:default}
td button{margin-left:6px;padding:6px 10px}
dialog{border:0;border-radius:18px;max-width:min(400px,80vw);padding:26px;color:inherit}
dialog::backdrop{background:#102e4566}
dialog nav{justify-content:flex-end;margin-top:22px}
textarea{box-sizing:border-box;width:100%;height:80px;padding:12px;resize:none;border:1px solid #bad6d5;border-radius:8px}
@media(max-width:520px){.tabs button{padding:10px 8px}.tabs{font-size:13px}}

main{max-width:1440px;display:grid;grid-template-columns:196px minmax(0,1fr);gap:32px;padding:24px 3%}
header{padding:14px 4%}.workspace{min-width:0}.workspace>.top{margin-bottom:18px}
.tabs{display:flex;flex-direction:column;align-self:start;background:white;border:1px solid #dce7ea;border-radius:16px;padding:10px}
.tabs small{padding:14px 12px 6px;color:#708691;font-size:12px}
.tabs button{display:flex;align-items:center;gap:10px;text-align:left;padding:12px;font-size:14px}
.tabs button:hover{background:#e6f5f2;color:#076b70}.tabs svg{width:18px;height:18px}
.hero{background:repeating-radial-gradient(circle at 98% 140%,transparent 0 18px,#99e1d61c 19px 20px),linear-gradient(115deg,#12354a,#076b70);color:white;padding:30px}
.hero h2{font-size:26px;margin:10px 0}.hero p,.hero small{color:#ceefeb}.hero button{color:#076b70}.hero .action{background:#a4f5df;border-color:transparent;color:#103a40}
@media(max-width:1050px){main{display:block}.tabs{display:grid;grid-template-columns:repeat(5,1fr)}.tabs small{display:none}.tabs button{justify-content:center;padding:10px 4px}.cards{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:760px){.tabs{grid-template-columns:repeat(2,1fr)}.tabs button{justify-content:flex-start;padding-left:10px}.hero{padding:20px}.workspace :deep(.el-col){max-width:100%;flex:0 0 100%}}
.redeem{max-width:540px;margin:20px 0;background:#f5faf9}.redeem input{font-family:monospace}
.switch{background:transparent;border:none;color:#08736e;width:100%;margin-top:10px}
</style>
