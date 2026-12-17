<template>
  <div class="catalog">
    <template v-if="!guideOnly">
    <div class="row">
      <h2>模型价格</h2>
      <div class="tools">
        <select aria-label="按接入协议筛选" v-model="filterProtocol">
          <option value="">全部协议</option>
          <option v-for="p in protocols" :key="p" :value="p">{{ p }}</option>
        </select>
        <input type="search" v-model.trim="search" placeholder="搜索模型、分类或协议" aria-label="搜索模型、分类或协议">
      </div>
    </div>
    <div v-if="models.length" class="categories" role="group" aria-label="模型分类">
      <button v-for="[name,count] in categories" :key="name" :aria-pressed="category===name" @click="category=name">
        <ModelLogo v-if="name" :category="name" :logo="categoryLogos.get(name)" :size="19"/>
        {{ name || '全部' }} <span>{{ count }}</span>
      </button>
    </div>
    <p v-if="filtered.some(m => m.max_price)">价格区间表示不同线路的单价，按实际使用的线路结算。</p>
    <p v-if="busy">正在加载…</p>
    <p v-else-if="failed">模型目录加载失败。<button @click="load()">重试</button></p>
    <p v-else-if="!filtered.length">
      <template v-if="models.length">没有符合条件的模型 <button @click="resetFilters">清空筛选</button></template>
      <template v-else>暂无已定价且可用的模型</template>
    </p>
    <div class="grid">
      <section v-for="m in filtered" :key="m.model">
        <div class="row"><b class="model-name"><ModelLogo :name="m.model" :category="m.category" :logo="m.logo" :size="30"/>{{ m.model }}</b><button @click="copy(m.model)">复制名称</button></div>
        <p>{{ m.protocols.join(' · ') }} {{ m.stream ? ' · 流式' : '' }} {{ m.context ? ' · '+fmtInt(m.context)+' 上下文' : '' }}</p>
        <div class="period" v-if="m.windows?.length">当前{{ m.period ? '时段 '+m.period : '常规价' }} · 北京时间</div>
        <b v-if="m.free">免费</b>
        <dl v-else>
          <template v-for="(title,k) in labels" :key="k">
            <dt>{{ title }}</dt>
            <dd>
              <strong>{{ fmtUSD(m.price[k]) }}<template v-if="m.max_price?.[k] > m.price[k]"> – {{ fmtUSD(m.max_price[k]) }}</template></strong>
              <template v-if="m.reference_price?.[k] > 0">
                <span class="reference">官方价 {{ fmtUSD(m.reference_price[k]) }}</span>
                <span class="comparison" :class="{saving:(m.max_price?.[k] ?? m.price[k]) < m.reference_price[k]}">{{ compare(m.price[k],m.max_price?.[k] ?? m.price[k],m.reference_price[k]) }}</span>
              </template>
            </dd>
          </template>
        </dl>
        <details v-if="m.windows?.length">
          <summary>查看全天价格</summary>
          <p>每天按北京时间执行，按请求开始时间计价。</p>
          <div class="period-table"><table>
            <thead><tr><th>时段</th><th v-for="label in labels" :key="label">{{ label }}</th></tr></thead>
            <tbody>
              <tr v-for="w in m.windows" :key="w.start" :class="{current:m.period===w.start+'–'+w.end}">
                <th>{{ w.start }}–{{ w.end }}{{ w.start>w.end?' 次日':'' }}</th>
                <td v-for="(_,k) in labels" :key="k">{{ fmtUSD(w.price[k]) }}</td>
              </tr>
              <tr v-if="hasRegular(m.windows)" :class="{current:!m.period}">
                <th>其余时段</th>
                <template v-if="m.regular_price"><td v-for="(_,k) in labels" :key="k">{{ fmtUSD(m.regular_price[k]) }}<template v-if="m.regular_max_price?.[k]>m.regular_price[k]">–{{ fmtUSD(m.regular_max_price[k]) }}</template></td></template>
                <td v-else colspan="4">未定价，暂停调用</td>
              </tr>
            </tbody>
          </table></div>
        </details>
        <button @click="choose(m)">查看接入示例 →</button>
      </section>
    </div>
    </template>
    <IntegrationGuide v-else :models="models" :base="base" :busy="busy" :failed="failed"
      v-model:selected="selected" v-model:protocol="protocol" @copy="copy" @retry="load()" />
  </div>
</template>
<script setup lang="ts">
import { ref,computed,onMounted,onUnmounted } from 'vue'
import { api } from '../api/client'
import { modelCategory } from '../utils/modelCategory'
import IntegrationGuide from './IntegrationGuide.vue'
import ModelLogo from './ModelLogo.vue'
import { fmtUSD,fmtInt,copyText } from '../utils/format'
import { ElMessage } from '../element'
const props=defineProps<{account?:number;guideOnly?:boolean}>()
const models=ref<any[]>([]),search=ref(''),base=ref(''),busy=ref(false),failed=ref(false)
const selected=ref<any>(),protocol=ref('Chat')
const labels={In:'输入',Out:'输出',CacheRead:'缓存读取',CacheWrite:'缓存写入'}
const minute=(s:string)=>Number(s.slice(0,2))*60+Number(s.slice(3))
function hasRegular(windows:{start:string;end:string}[]){
  return windows.reduce((total,w)=>total+(minute(w.end)-minute(w.start)+1440)%1440,0)<1440
}
let timer:number|undefined
let disposed=false
function scheduleRefresh(serverMs:number){
  if(disposed || !serverMs)return
  const now=(serverMs+8*3600000)%86400000
  let delay=Infinity
  for(const m of models.value)for(const w of m.windows||[])for(const time of [w.start,w.end]){
    const diff=minute(time)*60000-now
    delay=Math.min(delay,diff>0?diff:diff+86400000)
  }
  if(Number.isFinite(delay))timer=window.setTimeout(()=>load(true),delay+100)
}
onUnmounted(()=>{disposed=true;window.clearTimeout(timer)})
function compare(low:number,high:number,reference:number){
  const round=(v:number)=>Number(v.toFixed(2))
  if(low===reference && high===reference)return '同价'
  if(high>=reference){
    if(low<reference)return '部分线路优惠'
    if(low===reference)return '部分线路高于官方价'
    return '高于官方价'
  }
  const min=round(low/reference*10),max=round(high/reference*10)
  if(max===0)return '低于 0.01 折'
  if(max===10)return '低于官方价'
  return (min===max?max:(min||'<0.01')+'–'+max)+' 折'
}
const category=ref(''),filterProtocol=ref('')
const categoryLogos=computed(()=>{
  const icons=new Map<string,string>()
  for(const m of models.value)if(m.logo && !icons.has(m.category))icons.set(m.category,m.logo)
  return icons
})
const protocols=computed(()=>[...new Set<string>(models.value.flatMap(m=>m.protocols))])
const matches=computed(()=>models.value.filter(m=>
  (!filterProtocol.value || m.protocols.includes(filterProtocol.value)) &&
  [m.model,m.category,...m.protocols].join(' ').toLowerCase().includes(search.value.toLowerCase())))
const categories=computed(()=>{
  const counts=new Map<string,number>([['',matches.value.length]])
  for(const m of models.value)counts.set(m.category,0)
  for(const m of matches.value)counts.set(m.category,(counts.get(m.category)||0)+1)
  return counts
})
const filtered=computed(()=>matches.value.filter(m=>!category.value||m.category===category.value))
function resetFilters(){search.value='';category.value='';filterProtocol.value=''}
const emit=defineEmits(['guide'])
function choose(m:any){
  emit('guide')
  selected.value=m
  protocol.value=m.protocols[0]

}
async function copy(value:string){
  try { await copyText(value);ElMessage.success('已复制') } catch {ElMessage.warning('请手动复制')}
}
async function load(refresh=false){
  window.clearTimeout(timer)
  busy.value=!refresh;failed.value=false
  try{
    const res=await api.catalog({account_id:props.account})
    models.value=(res.items||[]).map((m:any)=>({...m,category:modelCategory(m.model,m.category)}))
    if(!categories.value.has(category.value))category.value=''
    if(!protocols.value.includes(filterProtocol.value))filterProtocol.value=''
    selected.value=models.value.find(m=>m.model===selected.value?.model) || models.value[0]
    if(!selected.value?.protocols.includes(protocol.value))protocol.value=selected.value?.protocols[0] || "Chat"
    base.value=res.base_url || ""
    scheduleRefresh(res.server_ms)
  }catch{failed.value=true;models.value=[];selected.value=undefined}finally{busy.value=false}
}
onMounted(()=>load())
</script>
<style scoped>
.row{display:flex;align-items:center;gap:10px;justify-content:space-between;flex-wrap:wrap;margin:10px 0}
.tools,.categories{display:flex;gap:8px;flex-wrap:wrap;max-width:100%}
.categories{margin:18px 0 14px}
.categories button{display:inline-flex;align-items:center;gap:8px;padding:7px 12px;overflow-wrap:anywhere}
.categories span{font-size:12px;opacity:.85;font-variant-numeric:tabular-nums}
.model-name{display:flex;align-items:center;gap:9px;min-width:0;font-size:16px}
.categories button[aria-pressed=true]{background:#ddf6f0;color:#005a52;border-color:#078575;font-weight:600}
.categories button:hover{border-color:#076c69}
h2{margin:0}p{line-height:1.7;color:#567384}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(310px,100%),1fr));gap:12px;margin:18px 0}
section{padding:18px;border:1px solid #d7e8e8;border-radius:14px;background:#f8fcfc;overflow-wrap:anywhere}
button,select,input{font:inherit;border:1px solid #c7deda;background:white;color:#076c69;padding:8px;border-radius:8px;max-width:100%}
button{cursor:pointer}dl{display:grid;grid-template-columns:auto 1fr;gap:12px 8px;align-items:baseline;font-variant-numeric:tabular-nums}
dd{display:flex;justify-content:flex-end;align-items:baseline;gap:5px 9px;flex-wrap:wrap;margin:0}
.reference{font-size:12px;color:#567384}
.comparison{font-size:12px;font-weight:600;color:#53677a}
.saving{background:#d9f5eb;color:#006752;border-radius:5px;padding:2px 6px}
.period{font-size:13px;color:#006752;font-weight:600}
details{font-size:13px;margin:15px 0;border-top:1px solid #d7e8e8;padding-top:12px}
summary{cursor:pointer;color:#076c69}
.period-table{overflow:auto}
table{border-collapse:collapse;width:100%;font-size:12px;white-space:nowrap;font-variant-numeric:tabular-nums}
td,th{text-align:right;padding:8px 4px}
th:first-child{text-align:left}
.current{background:#d9f5eb;color:#006752}
</style>
