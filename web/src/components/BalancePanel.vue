<template>
  <div class="snapshot">
    <template v-if="active">
      <b v-for="x in state.result?.balance_infos" :key="x.currency">{{ x.currency }} {{ x.total_balance }}</b>
      <span v-if="state.paused" class="bad">已暂停路由</span>
      <span v-else-if="state.low" class="bad">{{ state.result?.is_available?'低余额':'不可用' }}</span>
      <span v-if="state.failure" class="bad" :title="state.failure">查询失败 · {{ state.result?'显示上次值':'暂无数据' }}</span>
      <small>{{ state.success_at ? fmtTime(state.success_at) : '尚未查询成功' }}</small>
      <el-button link type="primary" :loading="busy" @click="refresh">刷新</el-button>
    </template>
    <el-button link type="primary" @click="open">{{ sandbox?'Lua 试跑':'余额设置' }}</el-button>
  </div>
  <el-dialog v-model="visible" append-to-body destroy-on-close width="min(720px,95vw)" :title="site.name+' · 上游余额'" :close-on-click-modal="false">
    <div class="wallet">
      <div v-if="active" class="summary">
        <div v-for="x in state.result?.balance_infos" :key="x.currency">
          <strong>{{ x.currency }} {{ x.total_balance }}</strong>
          <span v-if="x.granted_balance">　赠金 {{ x.granted_balance }}　充值 {{ x.topped_up_balance }}</span>
        </div>
        <span v-if="state.failure" class="bad">上次查询失败 · {{ state.failure }}</span>
        <small>最近成功　{{ state.success_at?fmtTime(state.success_at):'暂无' }}</small>
      </div>
      <label v-if="!sandbox">查询方式
        <select v-model="form.mode" @change="changeMode">
          <option value="off">关闭</option><option value="deepseek">DeepSeek 官方</option><option value="lua">自定义接口 · Lua</option>
        </select>
      </label>
      <template v-if="form.mode!=='off'">
        <p v-if="form.mode==='deepseek'">GET https://api.deepseek.com/user/balance · 使用站点密钥查询官方余额和赠金。</p>
        <template v-else>
          <p v-if="sandbox">使用样例数据运行，不访问上游。测试通过后可复制脚本到站点的余额设置中。</p>
          <p v-else>请求固定发往 {{ origin }}，路径从根目录开始。站点密钥由网关注入，请勿把密钥写进脚本、路径或请求体。</p>
          <div v-if="!sandbox" class="request">
            <select v-model="form.method" aria-label="请求方式" @change="form.body=''"><option>GET</option><option>POST</option></select>
            <input v-model.trim="form.path" aria-label="站内路径" placeholder="/api/balance">
            <select v-model="form.auth" aria-label="认证方式"><option value="bearer">Bearer</option><option value="x-api-key">x-api-key</option><option value="none">无认证</option></select>
          </div>
          <label v-if="form.method==='POST'">JSON 请求体<textarea v-model="form.body" rows="2" placeholder="{}"></textarea></label>
          <label>Lua 解析脚本<textarea v-model="form.script" spellcheck="false" class="editor" rows="6"></textarea></label>
          <small>data 是响应 JSON，数组从 1 开始。可用 tonumber、tostring、type、ipairs、pairs、assert。返回 balance 和 currency，可选 available，默认按余额大于 0 判断。</small>
        </template>
        <template v-if="!sandbox"><div class="grid">
          <label>刷新间隔（分钟）<input type="number" min="0" max="1440" v-model.number="form.minutes"></label>
          <label>提醒币种<input maxlength="8" v-model.trim="form.currency" @change="form.currency=form.currency.toUpperCase()"></label>
          <label>低余额提醒阈值<input type="number" min="0" step="any" v-model.number="form.threshold"></label>
        </div>
        <small>0 分钟表示仅手动刷新。余额低于或等于阈值时在站点列表标记。</small>
        <label><input type="checkbox" v-model="form.pause"> 上游明确不可用时暂停此站点，恢复可用后自动重新参与路由</label>
        <small>需启用定时刷新。查询失败保持原路由状态，关闭监控将解除暂停。</small>
        </template><details :open="sandbox"><summary>离线调试 · 粘贴脱敏 JSON 样例</summary>
          <textarea aria-label="样例 JSON" rows="4" v-model="sample"></textarea>
          <el-button :disabled="busy" @click="test(true)">运行样例</el-button>
        </details>
        <el-button v-if="!sandbox" :disabled="busy" @click="test(false)">测试真实接口</el-button>
        <div v-if="preview" role="status" class="summary">{{ preview.is_available?'可用':'不可用' }}
          <b v-for="x in preview.balance_infos" :key="x.currency">　{{ x.currency }} {{ x.total_balance }}</b>
        </div>
      </template>
      <p class="bad" role="alert" v-if="failure">{{ failure }}</p>
      <details v-if="history.length"><summary>最近 {{ history.length }} 次成功记录</summary>
        <div v-for="(row,i) in history" :key="i">{{ fmtTime(row.at) }} <b v-for="x in row.result.balance_infos" :key="x.currency">　{{ x.currency }} {{ x.total_balance }}</b></div>
      </details>
    </div>
    <template #footer>
      <el-button :disabled="busy" @click="visible=false">取消</el-button>
      <el-button v-if="sandbox" type="primary" @click="copy">复制脚本</el-button>
      <el-button v-else type="primary" :loading="busy" @click="save">{{ form.mode==='off'?'保存并关闭监控':'保存并查询' }}</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../api/client'
import { fmtTime,copyText } from '../utils/format'
import { ElMessage } from '../element'
const props=defineProps<{site:any,state?:any,sandbox?:boolean}>()
const emit=defineEmits(['reload'])
const active=computed(()=>props.state && props.state.config.mode!=='off')
const origin=computed(()=>{try{return new URL(props.site.base_url).origin}catch{return ''}})
const visible=ref(false),busy=ref(false),form=ref<any>({}),sample=ref(''),preview=ref<any>(),failure=ref('')
const history=ref<any[]>([])
const template='local amount = tonumber(data.data.remaining) / 100\nreturn {balance=amount, currency="USD", available=amount>0}'
function changeMode(){
  if(form.value.mode==='lua'){
    if(!form.value.script)Object.assign(form.value,{path:'/api/balance',method:'GET',auth:'bearer',script:template,body:'',currency:'USD'})
    sample.value='{"data":{"remaining":1250}}'
  }else{
    if(form.value.mode==='deepseek')form.value.currency='CNY'
    sample.value='{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}'
  }
}
watch([form,sample],()=>{preview.value=undefined;failure.value=''},{deep:true})
async function open(){
  form.value=active.value?{...props.state.config}:{mode:'off',minutes:10,threshold:5,pause:false,currency:'USD'}
  if(props.sandbox && !form.value.script)form.value.mode='lua'
  const currency=props.sandbox?'USD':form.value.currency
  changeMode()
  form.value.currency=currency
  visible.value=true
  history.value=[]
  if(props.state)try{history.value=(await api.balanceHistory(props.site.id)).items}catch{ /* 已提示 */ }
}
async function action(fn:()=>Promise<void>){
  if(busy.value)return
  busy.value=true
  failure.value=''
  try{await fn()}catch(e){failure.value=e instanceof Error?e.message:'查询失败'}
  finally{busy.value=false}
}
function test(offline:boolean){
  preview.value=undefined
  const config={...form.value}
  const input=sample.value
  return action(async()=>{
    const result=props.sandbox?await api.previewBalance(config.script,JSON.parse(input)):await api.testBalance(props.site.id,config,offline?JSON.parse(input):undefined)
    if(JSON.stringify(config)===JSON.stringify(form.value)&&input===sample.value)preview.value=result
  })
}
async function copy(){
  try{await copyText(form.value.script);ElMessage.success('脚本已复制')}catch{ElMessage.warning('请手动复制脚本')}
}
function refresh(){
  return action(async()=>{await api.refreshBalance(props.site.id);emit('reload')})
}
function save(){
  const config={...form.value}
  return action(async()=>{
    await api.saveBalance(props.site.id,config)
    emit('reload')
    if(config.mode!=='off')await api.refreshBalance(props.site.id)
    emit('reload')
    visible.value=false
    ElMessage.success('余额配置已保存，请查看站点查询状态')
  })
}
</script>
<style scoped>
.snapshot b,.snapshot small,.snapshot span,.wallet small{display:block}
.snapshot b,.summary strong{color:#08796b;font-variant-numeric:tabular-nums}
small,.wallet p{color:#657786;line-height:1.6}.bad,.wallet .bad{color:#b64126}
.wallet{display:grid;gap:14px;max-height:61vh;overflow:auto;padding:0 10px 4px 0}
.wallet input:not([type=checkbox]),textarea,select{box-sizing:border-box;width:100%;display:block;margin-top:5px;border:1px solid #cfdae3;border-radius:7px;padding:9px;font:inherit;color:#22394a;background:white}
textarea.editor{background:#142f40;color:#d6fff5;font:14px/1.55 Consolas,monospace;resize:vertical}
.request,.grid{display:grid;grid-template-columns:90px 1fr 118px;gap:10px}.grid{grid-template-columns:repeat(3,1fr)}
.summary{padding:12px;background:#edf8f6;border-radius:9px}.summary strong{font-size:18px}
summary{cursor:pointer;color:#1768a4}details div{padding:6px 0}p{margin:0}
@media(max-width:580px){.grid,.request{grid-template-columns:1fr}}
</style>
