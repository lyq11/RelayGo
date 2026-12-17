<template>
  <el-button link type="primary" size="small" @click="open">实测</el-button>
  <el-dialog v-if="visible" v-model="visible" append-to-body title="真实协议测试" width="min(460px,92vw)" :close-on-click-modal="false">
    <p>{{ model.upstream_name }}</p>
    <el-select v-model="endpoint" :disabled="busy" @change="reset">
      <el-option v-for="p in paths" :key="p" :label="'POST /'+p" :value="p" />
    </el-select>
    <p><el-switch :disabled="busy || endpoint==='embeddings'" v-model="stream" active-text="流式请求" @change="result=null" /></p>
    <p>会向上游发送一条固定短请求，可能产生上游费用。生成上限 32 Token，不扣客户余额。</p>
    <div v-if="result" role="status">
      <b>{{ result.ok ? '测试通过' : '测试未通过' }}</b> · HTTP {{ result.status || '—' }}
      <p>耗时 {{ result.latency_ms }} ms · {{ result.usage ? '已返回用量' : '未返回用量' }}</p>
      <p v-if="result.error">{{ result.error }}</p>
    </div>
    <template #footer><el-button @click="visible=false">关闭</el-button>
      <el-button type="primary" :loading="busy" @click="test">确认发送一次</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import {ref,computed} from 'vue'
import {api} from '../api/client'
const props=defineProps<{model:any;openAi:boolean}>()
const paths=computed(()=>props.openAi?['chat/completions','responses','embeddings']:['messages'])
const visible=ref(false),busy=ref(false),endpoint=ref(''),stream=ref(false),result=ref<any>()
function reset(){result.value=null;stream.value=false}
function open(){reset();endpoint.value=paths.value[0];visible.value=true}
async function test(){
 if(busy.value)return
 busy.value=true;result.value=null
 try{result.value=await api.probeModel(props.model.id,{endpoint:endpoint.value,stream:stream.value,confirm:true})}
 finally{busy.value=false}
}
</script>
