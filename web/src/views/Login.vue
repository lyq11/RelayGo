<template>
  <div class="login-wrap">
    <div class="login-card">
      <h1><img src="/feiyu.svg" width="36" height="36" alt="">飞鱼 API · 管理登录</h1>
      <p class="muted">使用管理员账号登录控制台</p>
      <el-form @submit.prevent="submit">
        <el-form-item>
          <el-input v-model="username" autocomplete="username" placeholder="用户名" size="large" :prefix-icon="User" />
        </el-form-item>
        <el-form-item>
          <el-input
            v-model="password"
            type="password"
            placeholder="密码"
            size="large"
            show-password
            :prefix-icon="Lock"
            autocomplete="current-password"
          />
        </el-form-item>
        <p v-if="loginError" role="alert" style="color:#b42318">{{ loginError }}</p>
        <el-button native-type="submit" @click.prevent="submit" type="primary" size="large" :loading="loading" style="width: 100%">
          登录
        </el-button>
      </el-form>
      <a href="#/usage" style="display:block;text-align:center;margin-top:20px;color:#1768a4">客户中心登录 →</a>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from '../element'
import { User, Lock } from '@element-plus/icons-vue'
import { useAuthStore } from '../stores/auth'

const props = defineProps<{ entry: string }>()
const router = useRouter()
const auth = useAuthStore()
const username = ref('')
const password = ref('')
const loading = ref(false)

const loginError = ref('')
async function submit() {
  if (loading.value) return
  loginError.value = ''
  if (!username.value || !password.value) {
    ElMessage.warning('请输入用户名和密码')
    return
  }
  loading.value = true
  try {
    await auth.login(username.value.trim(), password.value, props.entry)
    router.replace('/dashboard')
  } catch (e) {
    loginError.value = e instanceof Error ? e.message : '登录失败，请重试'
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
.login-wrap {
  height: 100vh; display: flex; align-items: center; justify-content: center;
  background: linear-gradient(135deg, #1f2d3d 0%, #2b4a6f 60%, #409eff 100%);
}
.login-card {
  width: 380px; background: #fff; border-radius: 12px; padding: 34px 32px 30px;
  box-shadow: 0 12px 40px rgba(0, 0, 0, .28);
}
.login-card h1 { display: flex; align-items: center; gap: 10px; margin: 0 0 6px; font-size: 20px; }
.login-card p { margin: 0 0 22px; }
</style>
