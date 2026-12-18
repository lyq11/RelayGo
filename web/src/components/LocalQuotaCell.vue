<template>
  <div class="quota">
    <div class="line">
      <small v-if="result">{{result.plan}} · {{time(result.checked)}} 查询</small>
      <button type="button" @click="query" :disabled="loading">{{loading?'查询中…':result?'更新额度':'查额度'}}</button>
    </div>
    <small role="alert" v-if="error">{{error}}</small>
    <template v-if="result">
      <div v-for="(item,index) in result.windows" :key="index" class="period">
        <div class="line"><span>{{item.label || '可用额度'}}</span><strong>{{Number(item.remaining.toFixed(2))}}%</strong></div>
        <progress :value="item.remaining" max="100" :aria-label="item.label+'剩余比例'" :class="{low:item.remaining<15}"></progress>
        <small v-if="item.reset">{{time(item.reset)}} 重置</small>
      </div>
      <div v-if="result.credits">剩余积分 {{result.credits}}</div>
    </template>
  </div>
</template>
<script setup lang="ts">
import {ref} from 'vue'
import {api,type LocalQuota} from '../api/client'
const props=defineProps<{name:string}>()
const result=ref<LocalQuota>(),loading=ref(false),error=ref('')
const time=(ts:number)=>new Date(ts*1000).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false})
async function query(){
  if(loading.value)return
  loading.value=true
  error.value=''
  try{result.value=await api.localQuota(props.name)}
  catch(e){result.value=undefined;error.value=(e as Error).message}
  finally{loading.value=false}
}
</script>
<style scoped>
.quota{max-width:320px}
.line{display:flex;align-items:center;justify-content:space-between;gap:8px}
button{color:#176bce;background:white;border:1px solid #b9d5f7;cursor:pointer;border-radius:6px;padding:5px 9px;font:inherit}
button:disabled{opacity:.6}
.period{margin-top:8px;min-width:180px;font-size:13px}
small{color:#5a7187}
small[role=alert]{display:block;color:#b23b22;white-space:normal}
progress{width:100%;height:8px;accent-color:#108574;display:block;margin:3px 0}
.low{accent-color:#dc593a}
</style>
