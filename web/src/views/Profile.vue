<template>
  <div class="page">
    <div class="page-header"><div class="page-title">个人设置</div></div>
    <el-row :gutter="14">
      <el-col :span="10">
        <div class="card">
          <div class="chart-title" style="font-size: 14px; font-weight: 600; margin-bottom: 12px">账户信息</div>
          <div class="kv">
            <div class="k">用户名</div><div>{{ auth.user?.username }}</div>
            <div class="k">邮箱</div><div>{{ auth.user?.email || "未填写" }}</div>
            <div class="k">角色</div><div>{{ auth.user?.role === 'admin' ? '管理员（全平台）' : '账户用户' }}</div>
            <div class="k">绑定账户</div><div>{{ auth.user?.account_name || '-' }}</div>
            <div class="k">最近登录</div><div>{{ auth.user?.last_login_at ? fmtTime(auth.user.last_login_at) : '-' }}</div>
          </div>
        </div>
      </el-col>
      <el-col :span="14">
        <div class="card">
          <div class="chart-title" style="font-size: 14px; font-weight: 600; margin-bottom: 12px">修改密码</div>
          <el-form label-width="110px" style="max-width: 420px">
            <el-form-item label="原密码"><el-input v-model="oldPwd" type="password" show-password /></el-form-item>
            <el-form-item label="新密码"><el-input v-model="newPwd" type="password" show-password /></el-form-item>
            <el-form-item label="确认新密码"><el-input v-model="newPwd2" type="password" show-password /></el-form-item>
            <el-form-item>
              <el-button type="primary" :loading="saving" @click="submit">保存</el-button>
            </el-form-item>
          </el-form>
        </div>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { ElMessage } from '../element'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { fmtTime } from '../utils/format'

const auth = useAuthStore()
const oldPwd = ref('')
const newPwd = ref('')
const newPwd2 = ref('')
const saving = ref(false)

async function submit() {
  if (newPwd.value.length < 8) {
    ElMessage.warning('新密码至少 8 位')
    return
  }
  if (newPwd.value !== newPwd2.value) {
    ElMessage.warning('两次输入的新密码不一致')
    return
  }
  saving.value = true
  try {
    await api.changePassword(oldPwd.value, newPwd.value)
    auth.logout()
    ElMessage.success('密码已修改，请重新登录')
    if(location.hash.startsWith('#/usage')) location.reload()
    else location.hash='#/login'
    oldPwd.value = newPwd.value = newPwd2.value = ''
  } finally {
    saving.value = false
  }
}
</script>
