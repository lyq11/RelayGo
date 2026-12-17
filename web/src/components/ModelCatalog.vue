<template>
  <div class="catalog">
    <template v-if="!guideOnly"><div class="row"><h2>模型广场</h2><input type="search" v-model.trim="search" placeholder="搜索模型或协议" aria-label="搜索模型或协议"></div>
    <p>美元 / 百万 Token · 已包含账户倍率 {{ rate }}× · 可调用模型以当前 Key 的 /v1/models 返回为准。</p>
    <p v-if="filtered.some(m => m.max_price)">价格区间表示不同线路的单价，按实际使用的线路结算。</p>
    <p v-if="busy">正在加载…</p>
    <p v-else-if="failed">模型目录加载失败。<button @click="load">重试</button></p>
    <p v-else-if="!filtered.length">{{ search ? '没有符合条件的模型' : '暂无已定价且可用的模型' }}</p>
    <div class="grid">
      <section v-for="m in filtered" :key="m.model">
        <div class="row"><b>{{ m.model }}</b><button @click="copy(m.model)">复制名称</button></div>
        <p>{{ m.protocols.join(' · ') }} {{ m.stream ? ' · 流式' : '' }} {{ m.context ? ' · '+fmtInt(m.context)+' 上下文' : '' }}</p>
        <b v-if="m.free">免费</b>
        <dl v-else><template v-for="(title,k) in labels" :key="k"><dt>{{ title }}</dt><dd>{{ fmtUSD(m.price[k]) }}<template v-if="m.max_price?.[k] > m.price[k]"> – {{ fmtUSD(m.max_price[k]) }}</template></dd></template></dl>
        <button @click="choose(m)">查看接入示例 →</button>
      </section>
    </div>
    </template>
    <section v-if="guideOnly">
      <p v-if="failed">模型读取失败 <button @click="load">重试</button></p>
      <select v-if="models.length" aria-label="选择模型" v-model="selected" @change="protocol=selected.protocols[0]">
        <option v-for="m in models" :key="m.model" :value="m">{{ m.model }}</option>
      </select>
      <h2>接入指南</h2>
      <p>在「我的 API Key」创建密钥，将密钥放入本机环境变量 RELAYGO_API_KEY。以下示例在 Bash 中运行，实际请求可能产生费用。</p>
      <div class="row">Base URL <code>{{ base || '请向管理员获取含 /v1 的网关地址' }}</code><button v-if="base" @click="copy(base)">复制地址</button></div>
      <template v-if="selected">
        <div class="row"><b>{{ selected.model }}</b><select v-model="protocol" aria-label="接入协议"><option v-for="p in selected.protocols" :key="p">{{ p }}</option></select></div>
        <pre>{{ example }}</pre>
        <button @click="copy(example)">复制示例</button>
      </template>
    </section>
  </div>
</template>
<script setup lang="ts">
import { ref,computed,onMounted } from 'vue'
import { api } from '../api/client'
import { fmtUSD,fmtInt,copyText } from '../utils/format'
import { ElMessage } from '../element'
const props=defineProps<{account?:number;guideOnly?:boolean}>()
const models=ref<any[]>([]),search=ref(''),rate=ref(1),base=ref(''),busy=ref(false),failed=ref(false)
const selected=ref<any>(),protocol=ref('Chat')
const labels={In:'输入',Out:'输出',CacheRead:'缓存读取',CacheWrite:'缓存写入'}
const filtered=computed(()=>models.value.filter(m=>[m.model,...m.protocols].join(' ').toLowerCase().includes(search.value.toLowerCase())))
const emit=defineEmits(['guide'])
function choose(m:any){
  emit('guide')
  selected.value=m
  protocol.value=m.protocols[0]

}
async function copy(value:string){
  try { await copyText(value);ElMessage.success('已复制') } catch {ElMessage.warning('请手动复制')}
}
async function load(){
  busy.value=true;failed.value=false
  try{
    const res=await api.catalog({account_id:props.account})
    models.value=res.items || []
    selected.value=models.value[0]
    protocol.value=selected.value?.protocols[0] || "Chat"
    rate.value=res.rate_bp/10000
    base.value=res.base_url
  }catch{failed.value=true}finally{busy.value=false}
}
onMounted(load)
const quote=(s:string)=>"'"+s.replace(/'/g,"'\\''")+"'"
const example=computed(()=>{
  const msg=protocol.value==='Messages',resp=protocol.value==='Responses'
  const path=msg?'messages':resp?'responses':'chat/completions'
  const body={model:selected.value.model,...(resp?{input:'你好',max_output_tokens:64}:{messages:[{role:'user',content:'你好'}],max_tokens:64})}
  const headers=msg?'-H "x-api-key: $RELAYGO_API_KEY" -H "anthropic-version: 2023-06-01"':'-H "Authorization: Bearer $RELAYGO_API_KEY"'
  const url=base.value?quote(base.value+'/'+path):'"$RELAYGO_BASE_URL/'+path+'"'
  return 'curl '+url+' '+headers+' -H "Content-Type: application/json" -d '+quote(JSON.stringify(body))
})
</script>
<style scoped>
.row{display:flex;align-items:center;gap:10px;justify-content:space-between;flex-wrap:wrap;margin:10px 0}
h2{margin:0}p{line-height:1.7;color:#567384}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(310px,100%),1fr));gap:12px;margin:18px 0}
section{padding:18px;border:1px solid #d7e8e8;border-radius:14px;background:#f8fcfc;overflow-wrap:anywhere}
button,select,input{font:inherit;border:1px solid #c7deda;background:white;color:#076c69;padding:8px;border-radius:8px;max-width:100%}
button{cursor:pointer}dl{display:grid;grid-template-columns:auto 1fr;gap:8px}dd{text-align:right;margin:0}
pre{white-space:pre-wrap;background:#17374a;padding:16px;color:#dcfffb;border-radius:10px;line-height:1.7}
</style>
