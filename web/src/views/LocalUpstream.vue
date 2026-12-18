<template>
  <div class="page local">
    <div class="page-header">
      <div class="page-title">本地上游 <small>CLIProxyAPI {{ data?.version }}</small></div>
      <button :disabled="busy" @click="load">{{ busy ? '处理中…' : '刷新账号' }}</button>
    </div>
    <section v-if="error" class="card" role="alert">{{ error }}</section>
    <section v-else-if="data && !data.configured" class="card">
      <h3>连接 CLIProxyAPI</h3>
      <p>在飞鱼服务端配置管理地址和管理密钥，重启飞鱼后刷新。管理密钥与调用模型的 API Key 分开设置。</p>
      <code>MODLES_CLIPROXY_URL=http://127.0.0.1:8317</code>
      <p>通过环境变量 MODLES_CLIPROXY_KEY 提供管理密钥。容器部署请使用内网服务地址，不要公开管理端口。</p>
    </section>
    <template v-if="data?.configured">
      <section class="card">
        <div class="row">
          <div class="grow"><h3>添加 OAuth 账号</h3><p>在服务商页面登录并授权，CLIProxyAPI 保存凭证。<a href="#/sites">配置转发站点 →</a></p></div>
          <select v-model="provider" aria-label="授权平台" :disabled="busy || !!flow">
            <option v-for="[id,label] in providers" :key="id" :value="id">{{ label }}</option>
          </select>
          <button class="primary" @click="start" :disabled="busy || !!flow">发起授权</button>
        </div>
        <div class="flow" v-if="flow">
          <div class="row">
            <a class="primary" :href="flow.url" target="_blank" rel="noopener noreferrer">打开授权页 ↗</a>
            <strong v-if="flow.user_code">设备码 <code>{{ flow.user_code }}</code></strong>
            <span class="grow" role="status">{{ paused?'自动查询已暂停':'等待授权完成…' }}</span>
            <button v-if="paused" @click="poll" :disabled="working">继续查询</button>
            <button @click="cancel" :disabled="working">{{ data.version==='v8'?'取消授权':'停止等待' }}</button>
          </div>
          <p v-if="data.version==='v0'">旧版停止等待后，服务端的授权请求会保留到超时。</p>
          <template v-if="!flow.user_code">
            <p>如果登录后跳到 localhost 或 127.0.0.1 且无法连接，请复制浏览器地址栏的完整回调地址，在这里提交。请勿分享该地址。</p>
            <form class="row" @submit.prevent="submit">
              <input class="grow" v-model.trim="callback" type="password" aria-label="OAuth 回调地址" placeholder="仅在自动回调失败时填写" autocomplete="off">
              <button :disabled="!callback || working">提交回调</button>
            </form>
          </template>
        </div>
        <p role="status" v-if="message">{{ message }}</p>
      </section>
      <section class="card">
        <div class="row">
          <div class="grow"><h3>账号列表 · {{ rows.length }}</h3><p>已停用 {{ rows.filter(r=>r.disabled).length }} 个 · 仅管理本地认证文件，运行时账号只读。</p></div>
          <input type="search" placeholder="搜索账号或平台" aria-label="搜索账号或平台" v-model.trim="search">
        </div>
        <div class="scroll">
          <table><thead><tr><th>账号 / 认证文件</th><th>平台</th><th>状态</th><th>剩余额度</th><th>操作</th></tr></thead>
            <tbody><tr v-for="(row,index) in filtered" :key="row.name+':'+index">
              <td><strong>{{ row.email || row.name }}</strong><small v-if="row.email">{{ row.name }}</small></td>
              <td>{{ row.provider || '—' }}</td>
              <td><span class="badge" :class="{off:row.disabled,warning:!row.disabled && (row.unavailable || row.status==='error')}">{{ status(row) }}</span></td>
              <td><LocalQuotaCell v-if="row.quota && !row.disabled" :name="row.name" :key="row.name+revision"/><small v-else>{{row.disabled?'已停用':'暂不支持'}}</small></td>
              <td v-if="row.mutable">
                <button :disabled="busy" @click="change(row,false)">{{ row.disabled?'启用':'停用' }}</button>
                <button class="danger" :disabled="busy" @click="change(row,true)">删除</button>
              </td>
              <td v-else>只读</td>
            </tr></tbody>
          </table>
        </div>
        <p v-if="!filtered.length">{{ search?'没有匹配的账号':'暂无账号，请在上方发起授权。' }}</p>
      </section>
    </template>
  </div>
</template>
<script setup lang="ts">
import { computed,onMounted,onUnmounted,ref } from 'vue'
import { api,type LocalAccount,type LocalAccounts,type LocalFlow } from '../api/client'
import { ElMessage,ElMessageBox } from '../element'
import LocalQuotaCell from '../components/LocalQuotaCell.vue'
const revision=ref(0)
const data=ref<LocalAccounts>(),busy=ref(false),error=ref(''),search=ref('')
const provider=ref('codex'),flow=ref<LocalFlow>(),callback=ref(''),message=ref(''),paused=ref(false),working=ref(false)
const rows=computed(()=>data.value?.items || [])
const filtered=computed(()=>rows.value.filter(r=>[r.name,r.email,r.provider].join(' ').toLowerCase().includes(search.value.toLowerCase())))
const providers=computed(()=>[['codex','Codex'],['claude','Claude'],['antigravity','Antigravity'],
  ...(data.value?.version==='v0'?[['gemini','Gemini CLI']]:[['kimi','Kimi'],['xai','xAI']])])
function status(row:LocalAccount){
  if(row.disabled)return '已停用'
  if(row.unavailable)return '暂不可用'
  if(row.status==='error')return '异常'
  return ['ready','active'].includes(row.status)?'可用':row.status || '未知'
}
async function load(){
  busy.value=true
  try{
    data.value=await api.localAccounts()
    revision.value++
    if(!providers.value.some(([id])=>id===provider.value))provider.value='codex'
    error.value=''
  }catch(e){error.value=(e as Error).message;data.value=undefined}
  finally{busy.value=false}
}
async function change(row:LocalAccount,remove:boolean){
  if(!row.mutable || busy.value)return
  if(remove){
    try{await ElMessageBox.confirm('将从 CLIProxyAPI 删除认证文件「'+row.name+'」。该操作无法撤销，再次使用需要重新授权。','删除本地账号',{type:'warning',confirmButtonText:'确认删除',cancelButtonText:'取消'})}
    catch{return}
  }
  busy.value=true
  try{
    if(remove)await api.localDelete(row.name)
    else await api.localStatus(row.name,!row.disabled)
    ElMessage.success(remove?'账号已删除':row.disabled?'账号已启用':'账号已停用')
    await load()
  }catch{ /* API 拦截器提示 */ }finally{busy.value=false}
}
let timer:number|undefined,deadline=0,disposed=false
function stop(text:string){
  window.clearTimeout(timer)
  flow.value=undefined
  callback.value=''
  paused.value=false
  message.value=text
}
function schedule(){
  window.clearTimeout(timer)
  if(!disposed && flow.value)timer=window.setTimeout(poll,2500)
}
async function start(){
  if(flow.value || busy.value)return
  busy.value=true
  message.value=''
  try{
    const next=await api.localStart(provider.value)
    if(disposed)return
    if(new URL(next.url).protocol!=='https:')throw new Error('授权地址无效')
    flow.value=next
    deadline=Date.now()+next.expires_in*1000
    schedule()
  }catch(e){message.value=(e as Error).message}
  finally{busy.value=false}
}
async function poll(){
  const active=flow.value
  if(!active || working.value)return
  if(Date.now()>=deadline){stop('授权等待超时。请刷新列表检查账号，必要时重新授权。');return}
  working.value=true
  paused.value=false
  try{
    const res=await api.localFlow('poll',active.session)
    if(disposed || active!==flow.value)return
    if(res.status==='wait')schedule()
    else if(res.status==='ok'){
      stop('授权流程已结束，请核对列表中的账号。')
      search.value=''
      await load()
    }else stop('授权失败，请重新发起。')
  }catch{paused.value=true}
  finally{working.value=false}
}
async function submit(){
  if(!flow.value || working.value || !callback.value)return
  working.value=true
  window.clearTimeout(timer)
  try{
    const res=await api.localFlow('callback',flow.value.session,callback.value)
    if(res.status==='error'){stop('授权失败，请重新发起。');return}
    paused.value=false
    message.value='已提交回调，正在等待 CLIProxyAPI 确认。'
  }catch{message.value='回调提交失败，请核对地址。'}
  finally{callback.value='';working.value=false;if(!paused.value)schedule()}
}
async function cancel(){
  if(!flow.value || working.value)return
  window.clearTimeout(timer)
  working.value=true
  try{
    if(data.value?.version==='v8'){
      const res=await api.localFlow('cancel',flow.value.session)
      if(res.status!=='ok')throw new Error()
      stop('已取消本次授权。')
    }else stop('已停止等待。')
  }catch{stop('未能确认取消，请刷新列表核对账号。')}
  finally{working.value=false}
}
onMounted(load)
onUnmounted(()=>{disposed=true;stop('')})
</script>
<style scoped>
.local{font-size:14px}
.card{margin-bottom:16px}
h3{margin:0;font-size:16px}
p,small{color:#69778b;line-height:1.65;margin:6px 0}
small{font-size:13px;font-weight:400}
a{color:#1768a4;text-decoration:none}
.row{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.grow{flex:1 1 250px;min-width:0}
button,select,input,.primary{font:inherit;border:1px solid #d5deea;border-radius:6px;padding:8px 12px;background:white;color:#294660;max-width:100%;box-sizing:border-box}
button{cursor:pointer}
button:hover{border-color:#409eff}
button:disabled{opacity:.5;cursor:default}
.primary{background:#176bce;color:white;border-color:#176bce}
.flow{background:#f1f7ff;padding:16px;margin-top:12px;border-radius:8px}
.scroll{overflow:auto;margin-top:12px}
table{width:100%;border-collapse:collapse;text-align:left;white-space:nowrap}
th,td{padding:12px;border-bottom:1px solid #e8edf4}
th{background:#f7f9fc;color:#55687d;font-size:13px}
td:first-child{white-space:normal;overflow-wrap:anywhere;min-width:170px}
td small{display:block}
td button{padding:5px 9px}
.danger{color:#bf3434;margin-left:8px}
.badge{display:inline-block;border-radius:5px;padding:4px 8px;background:#e2f6ef;color:#086453}
.off{background:#eff2f5;color:#566377}
.warning,[role=alert]{background:#fff3dc;color:#8c5200}
</style>
