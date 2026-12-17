<template>
  <el-button :loading="busy" @click="open">客户公告</el-button>
  <el-dialog title="客户公告" v-model="visible" width="min(560px,94vw)" :close-on-click-modal="false">
    <p>发布后，客户首次进入客户中心时会自动看到弹窗。每次重新发布都需要再次确认。</p>
    <el-form label-position="top">
      <el-form-item label="公告标题"><el-input v-model="title" maxlength="100" show-word-limit /></el-form-item>
      <el-form-item label="公告正文"><el-input v-model="body" type="textarea" :rows="8" maxlength="4000" show-word-limit /></el-form-item>
    </el-form>
    <template #footer>
      <el-button v-if="published" type="danger" plain :disabled="busy" @click="save(false)">撤下公告</el-button>
      <el-button @click="visible=false">取消</el-button>
      <el-button type="primary" :loading="busy" :disabled="!title.trim() || !body.trim()" @click="save(true)">{{ published?'重新发布':'发布公告' }}</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api/client'
import { ElMessage } from '../element'
const visible=ref(false),busy=ref(false),published=ref(false),title=ref(''),body=ref('')
async function open(){
  busy.value=true
  try{
    const current=await api.announcement()
    title.value=current.title
    body.value=current.body
    published.value=current.published
    visible.value=true
  }finally{busy.value=false}
}
async function save(publish:boolean){
  busy.value=true
  try{
    await api.publishAnnouncement({title:title.value.trim(),body:body.value.trim(),published:publish})
    visible.value=false
    ElMessage.success(publish?'公告已发布':'公告已撤下')
  }finally{busy.value=false}
}
</script>
