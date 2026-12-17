<template>
  <template v-if="notice?.published">
    <button v-if="market" class="announcement" @click="show">
      <Bell aria-hidden="true"/><b>公告</b><span>{{ notice.title }}</span><small>查看 →</small>
    </button>
    <dialog ref="dialog" aria-labelledby="notice-title" :closedby="notice.read?'closerequest':'none'"
      @keydown.esc="guardClose" @cancel="guardClose" @close="restoreUnread">
      <div class="heading"><img src="/feiyu.svg" width="30" height="30" alt="">飞鱼 API · 公告</div>
      <h2 id="notice-title">{{ notice.title }}</h2>
      <div class="body" tabindex="0">{{ notice.body }}</div>
      <div class="actions"><button autofocus :disabled="saving" @click="acknowledge">{{ saving?'确认中…':notice.read?'关闭':'我知道了' }}</button></div>
    </dialog>
  </template>
</template>
<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { Bell } from '@element-plus/icons-vue'
import { api } from '../api/client'
const props=defineProps<{market:boolean}>()
type Notice={revision:number;title:string;body:string;published:boolean;read:boolean}
const notice=ref<Notice>(),dialog=ref<HTMLDialogElement>(),saving=ref(false)
let generation=0
function show(){
  if(dialog.value && !dialog.value.open)dialog.value.showModal()
}
function guardClose(event:Event){
  if(!notice.value?.read)event.preventDefault()
}
function restoreUnread(){
  if(notice.value?.published && !notice.value.read)show()
}
async function check(){
  if(saving.value)return
  const current=++generation
  try{
    const data=await api.announcement()
    if(current!==generation)return
    notice.value=data
    await nextTick()
    if(data.published && !data.read)show()
  }catch{ /* 公告接口失败不阻断客户中心 */ }
}
async function acknowledge(){
  if(!notice.value || saving.value)return
  if(notice.value.read){dialog.value?.close();return}
  generation++
  saving.value=true
  try{
    const latest=await api.readAnnouncement(notice.value.revision)
    if(!latest.published || latest.read)dialog.value?.close()
    notice.value=latest
  }catch{
    // The customer explicitly confirmed. Retry on the next visit if saving failed.
    notice.value.read=true
    dialog.value?.close()
  }finally{saving.value=false}
}
onMounted(check)
watch(()=>props.market,active=>{if(active)void check()})
</script>
<style scoped>
.announcement,.heading,.actions{display:flex;align-items:center;gap:10px}
.announcement{width:100%;margin:0 0 16px;padding:13px 16px;text-align:left;background:#e5f6f2;color:#07645f;border:1px solid #bde4da;border-radius:12px;font:inherit;cursor:pointer}
.announcement svg{width:19px;height:19px;flex:none}
.announcement span{flex:1;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.announcement:hover{border-color:#087c77}
dialog{box-sizing:border-box;width:min(480px,92vw);padding:28px;border:0;border-radius:20px;color:#16344a;box-shadow:0 20px 80px #102e452b}
dialog::backdrop{background:#102e4575;backdrop-filter:blur(3px)}
.heading{color:#08736e;font-weight:600}
h2{margin:22px 0 12px;font-size:23px;overflow-wrap:anywhere}
.body{line-height:1.85;white-space:pre-wrap;overflow-wrap:anywhere;max-height:45vh;overflow:auto;color:#425f70}
.actions{justify-content:flex-end;margin-top:24px}
.actions button{border:0;border-radius:9px;background:#08736e;color:white;cursor:pointer;font:inherit;padding:11px 25px}
</style>
