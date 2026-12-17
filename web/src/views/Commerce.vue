<template>
  <div class="page business">
    <div class="page-header"><div class="page-title">定价与利润</div><el-button :loading="busy" @click="load">刷新</el-button></div>
    <div class="filters">
      <el-select v-model="account" style="width:220px" @change="load">
        <el-option label="全部账户 · 标准售价" :value="0" />
        <el-option v-for="a in accounts" :key="a.id" :value="a.id" :label="a.name" />
      </el-select>
      <el-radio-group v-model="days" @change="load">
        <el-radio-button v-for="d in [1,7,30]" :key="d" :value="d">{{ d===1?'今天':'近 '+d+' 天' }}</el-radio-button>
      </el-radio-group>
    </div>
    <div v-if="failed" class="card">加载失败，请检查后台版本和数据库迁移后刷新。</div>
    <div v-else v-loading="busy">
      <div class="metrics">
        <article v-for="m in metrics" :key="m[0]" class="card">{{ m[0] }}<b>{{ m[1] }}</b></article>
      </div>
      <div class="card">
        <el-tabs v-model="tab">
          <el-tab-pane label="利润报表" name="profit">
            <p>毛利按实际扣费减上游成本计算，不含充值。成本不完整时不计算毛利。测试调用等额外支出未计入。</p>
            <el-table :data="rows" empty-text="所选周期内没有请求">
              <el-table-column label="对外模型" min-width="160"><template #default="{row}">{{ row.model || '未指定' }}</template></el-table-column>
              <el-table-column prop="requests" label="请求数" />
              <el-table-column v-for="col in ['revenue','cost','profit','margin']" :key="col" :label="head[col]" min-width="125">
                <template #default="{row}">{{ value(row,col) }}</template>
              </el-table-column>
            </el-table>
          </el-tab-pane>
          <el-tab-pane label="模型定价检查" name="models">
            <p>当前账户倍率 {{ rate }}× · 美元 / 百万 Token · 输入或输出售价缺失的线路不能调用。免费设置影响该模型所有账户与主备线路。</p>
            <p><a href="#/site-models">设置上游成本</a>　<a href="#/bindings">设置对外售价</a></p>
            <el-table :data="catalog" empty-text="请先添加并启用绑定目标">
              <el-table-column prop="model" label="对外模型" min-width="130" />
              <el-table-column prop="site" label="上游线路" min-width="180" />
              <el-table-column label="输入 / 输出成本" min-width="155"><template #default="{row}">{{ pair(row.cost) }}</template></el-table-column>
              <el-table-column label="输入 / 输出售价" min-width="155"><template #default="{row}">{{ row.free ? '免费' : pair(row.price) }}</template></el-table-column>
              <el-table-column label="检查结果" min-width="145"><template #default="{row}">
                <el-tag :type="warning(row)?'warning':'success'">{{ warning(row) || '定价正常' }}</el-tag>
              </template></el-table-column>
              <el-table-column label="全局免费" width="100"><template #default="{row}">
                <el-switch :disabled="busy" :model-value="row.free" @change="setFree(row)" />
              </template></el-table-column>
            </el-table>
          </el-tab-pane>
          <el-tab-pane label="客户分组" name="groups">
            <p>先设置绑定售价，再乘以分组倍率。只影响后续请求，历史账单保持原价。低于 1 的倍率可能导致亏损。</p>
            <div class="filters">
              <el-input v-model="name" placeholder="分组名称" maxlength="64" style="width:180px" />
              <el-input-number v-model="factor" :precision="4" :min="0.0001" :max="100" :step="0.05" />
              <el-button type="primary" :disabled="busy || !name.trim() || !factor" @click="save">{{ editing ? '保存修改' : '创建分组' }}</el-button>
              <el-button v-if="editing" @click="clear">取消</el-button>
            </div>
            <div class="filters">
              <el-button v-for="g in groups" :key="g.id" :disabled="!g.id" @click="edit(g)">{{ g.name }} · {{ g.rate_bp/10000 }}× {{ g.id?'编辑':'' }}</el-button>
            </div>
            <el-table :data="accounts">
              <el-table-column label="账户" prop="name" />
              <el-table-column label="价格分组" min-width="215"><template #default="{row}">
                <el-select :model-value="members[row.id]||0" :disabled="busy" @change="(id:number)=>assign(row,id)">
                  <el-option v-for="g in groups" :key="g.id" :label="g.name+' · '+g.rate_bp/10000+'×'" :value="g.id" />
                </el-select>
              </template></el-table-column>
            </el-table>
          </el-tab-pane>
        </el-tabs>
      </div>
    </div>
  </div>
</template>
<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {api} from '../api/client'
import {fmtUSD,fmtInt} from '../utils/format'
import {ElMessage} from '../element'
const account=ref(0),days=ref(7),rate=ref(1),tab=ref('profit'),busy=ref(false),failed=ref(false)
const rows=ref<any[]>([]),catalog=ref<any[]>([]),accounts=ref<any[]>([]),groups=ref<any[]>([])
const members=ref<Record<number,number>>({})
const editing=ref(0),factor=ref(1),name=ref('')
const head:Record<string,string>={revenue:'客户扣费',cost:'上游成本',profit:'毛利',margin:'毛利率'}
function value(row:any,col:string){
  if(col==='revenue')return fmtUSD(row.revenue)
  if(row.unknown)return '成本未知'
  if(col==='cost')return fmtUSD(row.cost)
  const profit=row.revenue-row.cost
  if(col==='profit')return fmtUSD(profit)
  return row.revenue?(100*profit/row.revenue).toFixed(2)+'%':'—'
}
const metrics=computed(()=>{
  const total={revenue:0,cost:0,unknown:0,requests:0}
  for(const row of rows.value)for(const k of Object.keys(total) as (keyof typeof total)[])total[k]+=row[k]
  return [...Object.keys(head).map(k=>[head[k],value(total,k)]),['成本未知请求',fmtInt(total.unknown)]]
})
function pair(p:any){return [p.In,p.Out].map(n=>n>0?fmtUSD(n):'未设置').join(' / ')}
function warning(row:any){
  if(!row.ready)return '未定价 · 已拦截'
  if(!row.cost.In||!row.cost.Out)return '成本未知'
  if(row.free)return '明确免费'
  if(['In','Out','CacheRead','CacheWrite'].some(k=>row.price[k]<(row.cost[k]||row.cost.In)))return '售价低于成本'
  return ''
}
let version=0
async function load(){
  const current=++version
  busy.value=true
  try{
    const now=new Date()
    const date=(n:number)=>{
      const d=new Date(now.getFullYear(),now.getMonth(),now.getDate()+n)
      return [d.getFullYear(),String(d.getMonth()+1).padStart(2,'0'),String(d.getDate()).padStart(2,'0')].join('-')
    }
    const params={account_id:account.value}
    const [a,g,c,r]=await Promise.all([api.listAccounts(),api.pricingGroups(),api.catalog({...params,manage:1}),api.profit({...params,from:date(1-days.value),to:date(1)})])
    if(current!==version)return
    accounts.value=a.items||[];groups.value=g.groups;members.value=g.members
    catalog.value=c.items;rows.value=r.rows;rate.value=c.rate_bp/10000
    failed.value=false
  }catch{if(current===version)failed.value=true}
  finally{if(current===version)busy.value=false}
}
async function change(body:any,params?:any){
  busy.value=true
  try{await api.setPricing(body,params);ElMessage.success('设置已保存');await load();return true}
  catch{return false}
  finally{busy.value=false}
}
function edit(g:any){editing.value=g.id;name.value=g.name;factor.value=g.rate_bp/10000}
function clear(){editing.value=0;name.value='';factor.value=1}
async function save(){
  if(!window.confirm('确认保存 '+name.value+' 的 '+factor.value+' 倍售价？将影响该组所有账户，低价可能产生亏损。'))return
  if(await change({action:'group',id:editing.value,name:name.value,rate_bp:Math.round(factor.value*10000)}))clear()
}
function assign(a:any,id:number){
  const group=groups.value.find(g=>g.id===id)
  if(window.confirm('确认将 '+a.name+' 调为 '+group.name+' 组，按 '+group.rate_bp/10000+' 倍计费？'))change({action:'assign',id},{account_id:a.id})
}
function setFree(row:any){
  if(window.confirm('确认'+(row.free?'取消':'启用')+'「'+row.model+'」全局免费？所有客户及主备线路都会受影响，上游仍可能收费。'))change({action:'free',id:row.id,free:!row.free})
}
onMounted(load)
</script>
<style scoped>
.metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(155px,1fr));gap:12px;margin-bottom:18px}
article,p{font-size:14px;color:#65768a}b{display:block;color:#15364a;font-size:22px;margin-top:10px;overflow-wrap:anywhere}
article:first-child{background:#12595e;color:#d2efea}article:first-child b{color:white}
p{line-height:1.7}a{color:#087c77}
</style>
