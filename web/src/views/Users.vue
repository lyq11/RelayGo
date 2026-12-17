<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">控制台用户</div>
      <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>新建用户</el-button>
    </div>

    <el-alert type="info" :closable="false" style="margin-bottom: 12px">
      <code>admin</code> 可以看到并管理全平台所有数据；<code>account</code> 只能看到自己账户下的 Key、日志、统计与预算。
    </el-alert>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column prop="id" label="ID" width="70" />
        <el-table-column prop="email" label="邮箱" min-width="200" />
        <el-table-column prop="username" label="用户名" min-width="140" />
        <el-table-column label="角色" width="110">
          <template #default="{ row }">
            <el-tag :type="row.role === 'admin' ? 'danger' : 'info'" size="small">{{ row.role }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="绑定账户" width="150">
          <template #default="{ row }">{{ row.account_name || '-' }}</template>
        </el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="row.status === 1 ? 'success' : 'danger'" size="small">{{ row.status === 1 ? '启用' : '停用' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近登录" width="160">
          <template #default="{ row }">{{ row.last_login_at ? fmtTime(row.last_login_at) : '-' }}</template>
        </el-table-column>
        <el-table-column label="创建时间" width="160">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="160" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="form.id ? '编辑用户' : '新建用户'" width="520px">
      <el-form label-width="110px">
        <el-form-item label="邮箱" :required="!form.id || !!form.email"><el-input v-model.trim="form.email" type="email" maxlength="254" placeholder="name@example.com" /></el-form-item>
        <el-form-item label="用户名"  required><el-input v-model="form.username" /></el-form-item>
        <el-form-item :label="form.id ? '重置密码（留空不改）' : '密码'" :required="!form.id">
          <el-input v-model="form.password" show-password placeholder="至少 8 位" />
        </el-form-item>
        <el-form-item label="角色">
          <el-radio-group v-model="form.role">
            <el-radio-button label="admin">管理员</el-radio-button>
            <el-radio-button label="account">账户用户</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="form.role === 'account'" label="绑定账户" required>
          <el-select v-model="form.account_id" placeholder="选择账户" style="width: 100%">
            <el-option v-for="a in accounts" :key="a.id" :label="a.name" :value="a.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="状态">
          <el-switch v-model="form.status" :active-value="1" :inactive-value="0" active-text="启用" inactive-text="停用" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router'
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { fmtTime } from '../utils/format'

const route = useRoute()
const items = ref<any[]>([])
const accounts = ref<any[]>([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const form = ref<any>({})

async function load() {
  loading.value = true
  try {
    items.value = (await api.listUsers()).items || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { email:'', username: '', password: '', role: 'account', account_id: null, status: 1 }
  dialog.value = true
}

function openEdit(row: any) {
  form.value = { ...row, password: '' }
  dialog.value = true
}

async function save() {
  if ((!form.value.id || form.value.email) && !/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(form.value.email || '')) {
    ElMessage.warning('请填写有效的邮箱地址')
    return
  }
  if (!form.value.username) {
    ElMessage.warning('请填写用户名')
    return
  }
  if (!form.value.id && (form.value.password || '').length < 8) {
    ElMessage.warning('密码至少 8 位')
    return
  }
  saving.value = true
  try {
    const body: any = {
      email: form.value.email || undefined,
      username: form.value.username,
      role: form.value.role,
      account_id: form.value.role === 'account' ? form.value.account_id : null,
      status: form.value.status,
    }
    if (form.value.password) body.password = form.value.password
    if (form.value.id) await api.updateUser(form.value.id, body)
    else await api.createUser(body)
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除用户「${row.username}」？`, '确认删除', { type: 'warning' })
  await api.deleteUser(row.id)
  ElMessage.success('已删除')
  load()
}

onMounted(async () => {
  try {
    accounts.value = (await api.listAccounts({})).items || []
    const account = Number(route.query.account)
    if (accounts.value.some(a => a.id === account)) {
      openCreate()
      form.value.account_id = account
    }
  } catch (e) {}
  load()
})
</script>
