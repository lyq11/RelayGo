<template>
  <el-dialog v-model="visible" :title="'分时定价 · '+model" width="min(940px,96vw)" :close-on-click-modal="false">
    <p>每天按北京时间执行，跨午夜请直接填写次日结束时间。请求按开始时间计价，未覆盖时段使用常规售价。</p>
    <p>四项售价均为美元 / 百万 Token，保存后再按客户分组倍率计费。全局免费的模型仍免费。</p>
    <div class="scroll" v-if="rows.length">
      <table>
        <thead><tr><th>开始</th><th>结束</th><th v-for="title in labels" :key="title">{{ title }}</th><th>操作</th></tr></thead>
        <tbody><tr v-for="(row,index) in rows" :key="index">
          <td><input type="time" v-model="row.start" aria-label="开始时间"></td>
          <td><input type="time" v-model="row.end" aria-label="结束时间"><small v-if="row.end && row.end<row.start">次日</small></td>
          <td v-for="(title,i) in labels" :key="title"><input v-model.trim="row.values[i]" :aria-label="title" inputmode="decimal" placeholder="必填"></td>
          <td><el-button link type="danger" @click="rows.splice(index,1)">移除</el-button></td>
        </tr></tbody>
      </table>
    </div>
    <p v-else>全天使用常规售价。</p>
    <el-button plain type="primary" @click="add">添加时段</el-button>
    <p v-if="error" role="alert">{{ error }}</p>
    <template #footer>
      <el-button @click="visible=false">取消</el-button>
      <el-button type="primary" :loading="busy" @click="save">{{ rows.length?'保存分时定价':'恢复全天常规价' }}</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api/client'
import { ElMessage } from '../element'
import { fromMicro,toMicro } from '../utils/format'
const labels=['输入','输出','缓存读取','缓存写入']
const keys=['In','Out','CacheRead','CacheWrite']
const visible=ref(false),busy=ref(false),model=ref(''),id=ref(0),error=ref('')
const rows=ref<{start:string;end:string;values:string[]}[]>([])
async function open(binding:{id:number;public_name:string}){
  if(busy.value)return
  busy.value=true
  try{
    const data=await api.priceWindows(binding.id)
    rows.value=(data.windows||[]).map((w:any)=>({start:w.start,end:w.end,values:keys.map(k=>String(fromMicro(w.price[k])))}))
    id.value=binding.id
    model.value=binding.public_name
    error.value=''
    visible.value=true
  }finally{busy.value=false}
}
defineExpose({open})
function add(){
  const previous=rows.value[rows.value.length-1]
  rows.value.push({start:previous?.end||'00:00',end:'',values:['','','','']})
}
function minutes(hm:string){
  const [h,m]=hm.split(':').map(Number)
  return h*60+m
}
async function save(){
  error.value=''
  const occupied=new Set<number>()
  const windows=[]
  for(const [i,row] of rows.value.entries()){
    const prefix='第 '+(i+1)+' 段'
    const validTime=/^(?:[01]\d|2[0-3]):[0-5]\d$/
    if(!validTime.test(row.start) || !validTime.test(row.end) || row.start===row.end){error.value=prefix+'请填写不同的起止时间';return}
    for(let m=minutes(row.start);m!==minutes(row.end);m=(m+1)%1440){
      if(occupied.has(m)){error.value=prefix+'与其他时段重叠';return}
      occupied.add(m)
    }
    if(row.values.some(v=>!/^(?:\d+\.?\d{0,6}|\.\d{1,6})$/.test(v)||toMicro(v)<=0||!Number.isSafeInteger(toMicro(v)))){
      error.value=prefix+'请填写四个正数售价，最多 6 位小数';return
    }
    windows.push({start:row.start,end:row.end,price:Object.fromEntries(keys.map((k,j)=>[k,toMicro(row.values[j])]))})
  }
  busy.value=true
  try{
    await api.savePriceWindows(id.value,windows)
    visible.value=false
    ElMessage.success('分时定价已保存')
  }finally{busy.value=false}
}
</script>
<style scoped>
.scroll{overflow:auto;max-height:45vh;margin:16px 0}
table{border-collapse:collapse;width:100%;text-align:left}
th{background:#f4f8fb}
td,th{padding:10px 5px;border-bottom:1px solid #e5edf2}
input{box-sizing:border-box;min-width:95px;width:100%;padding:8px;border-radius:6px;border:1px solid #cdd8e3}
small{color:#096a66}
[role=alert]{color:#b43521}
</style>
