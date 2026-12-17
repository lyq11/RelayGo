<template>
  <section class="cc">
    <strong>一键导入 CC Switch</strong>
    <p v-if="loading">正在加载模型…</p>
    <p v-else-if="failed">读取模型失败。<button type="button" @click="load">重试</button></p>
    <p v-else-if="!endpoint">请联系管理员配置公开的 API 地址。</p>
    <p v-else-if="!options.length">请选择支持流式 Messages 或 Responses 的模型。</p>
    <template v-else>
      <p>请选择模型和客户端，在本机 <a href="https://github.com/farion1231/cc-switch/releases" target="_blank" rel="noopener noreferrer">CC Switch</a> 中确认导入。链接含访问凭证，请勿分享。</p>
      <div class="fields">
        <select v-model="modelId" :disabled="pending" aria-label="导入模型">
          <option v-for="m in options" :key="m.model" :value="m.model">{{ m.model }}</option>
        </select>
        <select v-model="app" :disabled="pending" aria-label="导入目标">
          <option v-for="target in targets" :key="target.id" :value="target.id">{{ target.name }}</option>
        </select>
        <button type="button" :disabled="!valid || pending" @click="launch">{{ pending?'正在导入…':'导入 CC Switch' }}</button>
      </div>
      <small>{{ endpoint }} · {{ current?.model }}</small>
      <p v-if="launchFailed" role="alert">导入失败，请检查密钥状态和 CC Switch 安装情况后重试。</p>
      <p v-if="attempted" role="status">请在 CC Switch 中确认。若未弹出，请检查安装和浏览器的外部应用权限，或使用手动配置。</p>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api } from '../api/client'
import { apiBase, ccSwitchLink, openCCSwitch, type GuideModel } from '../utils/guide'
const props=defineProps<{secret?:string;account?:number;keyId?:number}>()
const apps=[
  {id:'codex',name:'Codex',protocol:'Responses'},
  {id:'claude',name:'Claude Code',protocol:'Messages'}
]
const models=ref<GuideModel[]>([]),modelId=ref(''),baseURL=ref('')
const loading=ref(false),failed=ref(false),attempted=ref(false),app=ref('')
const pending=ref(false),launchFailed=ref(false)
let disposed=false
onUnmounted(()=>{disposed=true})
const options=computed(()=>models.value
  .filter(m=>m.stream && apps.some(a=>m.protocols.includes(a.protocol))))
const current=computed(()=>options.value.find(m=>m.model===modelId.value) || options.value[0])
const targets=computed(()=>apps.filter(a=>current.value?.protocols.includes(a.protocol)))
watch(targets,list=>{
  if(!list.some(a=>a.id===app.value))app.value=list[0]?.id || ''
},{immediate:true})
const endpoint=computed(()=>{
  const url=apiBase(baseURL.value)
  return app.value==='claude'?url.slice(0,-3):url
})
const valid=computed(()=>current.value && endpoint.value && targets.value.some(a=>a.id===app.value)
  && !!(props.secret || props.keyId))
watch([current,app,endpoint],()=>{attempted.value=false;launchFailed.value=false})
async function load(){
  loading.value=true
  failed.value=false
  try{
    const res=await api.catalog({account_id:props.account})
    models.value=res.items || []
    baseURL.value=res.base_url || ''
    modelId.value=options.value[0]?.model || ''
  }catch{failed.value=true}finally{loading.value=false}
}
onMounted(load)
async function launch(){
  if(!valid.value || !current.value || pending.value)return
  pending.value=true
  attempted.value=false
  launchFailed.value=false
  try{
    const credential=props.secret || (await api.switchCredential(props.keyId!)).credential
    if(disposed)return
    if(!credential){launchFailed.value=true;return}
    openCCSwitch(ccSwitchLink(app.value,endpoint.value,current.value.model,credential))
    attempted.value=true
  }catch{launchFailed.value=true}
  finally{pending.value=false}
}
</script>
<style scoped>
.cc{background:#effaf7;color:#164144;border:1px solid #c9e9df;border-radius:12px;padding:16px;margin:16px 0;overflow-wrap:anywhere}
.cc p,small{font-size:13px;line-height:1.65;color:#456475;margin:8px 0}
small{display:block;margin-bottom:0}
a{color:#006752}
.fields{display:flex;gap:8px;flex-wrap:wrap}
select,button{font:inherit;border:1px solid #bdded7;border-radius:8px;background:white;color:#164144;padding:8px;min-width:0;max-width:100%;box-sizing:border-box}
select{flex:1 1 135px}
button{background:#076c69;color:white;cursor:pointer}
button:disabled{opacity:.55;cursor:default}
</style>
