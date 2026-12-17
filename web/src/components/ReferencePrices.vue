<template>
  <el-button :disabled="!bindings.length" :loading="busy" @click="open">官方价管理</el-button>
  <el-dialog v-model="visible" title="模型广场官方价" width="min(860px, 96vw)" :close-on-click-modal="false">
    <p>按公开模型填写美元 / 百万 Token，最多 6 位小数。留空可取消该项对比。仅用于展示，不影响扣费。</p>
    <div class="tools">
      <el-button @click="download">下载 CSV 模板</el-button>
      <el-button @click="file?.click()">导入 CSV</el-button>
      <input ref="file" hidden type="file" accept=".csv,text/csv" @change="importFile">
    </div>
    <p>模板包含当前官方价。导入时按模型名匹配，文件中未列出的模型保持不变。请核对后保存。</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <div class="sheet">
      <table>
        <thead><tr><th>公开模型</th><th v-for="title in titles" :key="title">{{ title }}</th></tr></thead>
        <tbody><tr v-for="row in rows" :key="row.id" :class="{changed:changed(row)}">
          <th>{{ row.model }}</th>
          <td v-for="(title,i) in titles" :key="title">
            <input v-model.trim="row.values[i]" inputmode="decimal" :aria-label="row.model+' '+title" placeholder="—">
          </td>
        </tr></tbody>
      </table>
    </div>
    <template #footer>
      <el-button @click="visible=false">取消</el-button>
      <el-button type="primary" :loading="busy" :disabled="!edits.length" @click="save">保存官方价（{{ edits.length }}）</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../api/client'
import { ElMessage } from '../element'
import { fromMicro, toMicro } from '../utils/format'

const props=defineProps<{bindings:{id:number;public_name:string}[]}>()
const keys=['In','Out','CacheRead','CacheWrite']
const titles=['输入','输出','缓存读取','缓存写入']
const header=['公开模型',...titles].join(',')
type Row={id:number;model:string;values:string[];original:string[]}
const file=ref<HTMLInputElement>(), rows=ref<Row[]>([])
const visible=ref(false), busy=ref(false), notice=ref('')
const changed=(row:Row)=>row.values.some((v,i)=>v!==row.original[i])
const edits=computed(()=>rows.value.filter(changed))

async function open(){
  busy.value=true
  try{
    const {prices}=await api.referencePrices()
    rows.value=props.bindings.map(({id,public_name})=>{
      const values=keys.map(k=>prices[id]?.[k]?String(fromMicro(prices[id][k])):'')
      return {id,model:public_name,values,original:[...values]}
    })
    notice.value=''
    visible.value=true
  }finally{busy.value=false}
}

// Escape spreadsheet formula prefixes and quote model names containing commas.
function modelCell(name:string){
  return '"'+(/^[=+@'\-]/.test(name)?"'":"")+name.replace(/"/g,'""')+'"'
}
function download(){
  const lines=rows.value.map(row=>[modelCell(row.model),...row.original].join(','))
  const link=document.createElement('a')
  link.href=URL.createObjectURL(new Blob(['\uFEFF'+[header,...lines].join('\r\n')],{type:'text/csv;charset=utf-8'}))
  link.download='飞鱼官方价.csv'
  link.click()
  URL.revokeObjectURL(link.href)
}
function validate(values:string[], model:string){
  values.forEach((v,i)=>{
    if(v && (!/^(?:\d+\.?\d{0,6}|\.\d{1,6})$/.test(v) || !Number.isSafeInteger(toMicro(v)) || toMicro(v)<=0))
      throw new Error(model+' 的'+titles[i]+'官方价须为正数，最多 6 位小数')
  })
}
async function importFile(event:Event){
  const input=event.target as HTMLInputElement
  const csv=input.files?.[0]
  input.value=''
  if(!csv)return
  try{
    if(csv.size>1024*1024)throw new Error('CSV 文件不能超过 1 MB')
    const lines=(await csv.text()).trim().split(/\r?\n/).filter(line=>line.trim())
    if(lines.shift()?.replace(/"/g,'')!==header || !lines.length)throw new Error('请使用下载的 CSV 模板，保留表头和至少一条记录')
    const byName=new Map(rows.value.map(r=>[r.model,r]))
    const updates=new Map<Row,string[]>()
    for(const line of lines){
      const cells=line.match(/^(?:"((?:[^"]|"")*)"|([^",]+)),(.*)$/)
      if(!cells)throw new Error('无法解析 CSV，请检查模型名和列数')
      const name=(cells[1]??cells[2]).replace(/""/g,'"').replace(/^'(?=[=+@'\-])/,'')
      const row=byName.get(name)
      if(!row || updates.has(row))throw new Error('模型不存在或重复：'+name)
      const values=cells[3].split(',').map(v=>v.trim().replace(/^"([^"]*)"$/,'$1').trim())
      if(values.length!==4)throw new Error(name+' 需要四个价格列')
      validate(values,name)
      updates.set(row,values)
    }
    updates.forEach((values,row)=>row.values=values)
    notice.value='已读取 '+updates.size+' 个模型，尚未保存'
  }catch(e){notice.value=(e as Error).message}
}
async function save(){
  try{edits.value.forEach(r=>validate(r.values,r.model))}
  catch(e){notice.value=(e as Error).message;return}
  busy.value=true
  try{
    await api.saveReferencePrices(edits.value.map(r=>({id:r.id,model:r.model,
      price:Object.fromEntries(keys.map((k,i)=>[k,toMicro(r.values[i])]))})))
    visible.value=false
    ElMessage.success('模型广场官方价已更新')
  }finally{busy.value=false}
}
</script>
<style scoped>
.tools{display:flex;margin-top:16px}
.sheet{overflow:auto;max-height:44vh}
table{border-collapse:collapse;width:100%;text-align:left}
thead{position:sticky;top:0;background:#f3f7fb}
th,td{padding:9px 6px;border-bottom:1px solid #e5ebf1}
td input{width:100%;min-width:90px;box-sizing:border-box;padding:8px;border:1px solid #cdd8e3;border-radius:6px}
.changed{background:#eef9f6}
[role=status]{color:#955609}
</style>
