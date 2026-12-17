<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">API Key</div>
      <div>
        <el-input v-model="keyword" placeholder="搜索名称 / 前缀" clearable style="width: 200px; margin-right: 8px" @keyup.enter="load" @clear="load" />
        <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>新建 Key</el-button>
      </div>
    </div>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column prop="name" label="名称" min-width="140" show-overflow-tooltip />
        <el-table-column v-if="auth.isAdmin" prop="account_name" label="所属账户" width="130" show-overflow-tooltip />
        <el-table-column label="Key" width="200">
          <template #default="{ row }">
            <span class="mono">{{ row.key_prefix }}…{{ row.key_last4 }}</span>
          </template>
        </el-table-column>
        <el-table-column label="可用模型" min-width="150">
          <template #default="{ row }">
            <el-tag v-if="row.allowed_all_bindings" type="success" size="small">全部</el-tag>
            <span v-else class="muted">
              {{ (row.binding_ids || []).map((id: number) => bindingName(id)).join('、') || '（无）' }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="RPM / TPM" width="120">
          <template #default="{ row }">{{ row.rpm_limit || '不限' }} / {{ row.tpm_limit || '不限' }}</template>
        </el-table-column>
        <el-table-column label="过期时间" width="160">
          <template #default="{ row }">{{ row.expires_at ? fmtTime(row.expires_at) : '永不过期' }}</template>
        </el-table-column>
        <el-table-column label="最近使用" width="160">
          <template #default="{ row }">{{ row.last_used_at ? fmtTime(row.last_used_at) : '-' }}</template>
        </el-table-column>
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch :disabled="!auth.isAdmin && row.admin_disabled" :model-value="row.enabled" @change="(v: boolean) => toggle(row, v)" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="250" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="primary" size="small" @click="gotoLogs(row)">用量</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 新建 / 编辑 -->
    <el-dialog v-model="dialog" :title="form.id ? '编辑 API Key' : '新建 API Key'" width="560px">
      <el-form label-width="120px">
        <el-form-item v-if="auth.isAdmin && !form.id" label="所属账户" required>
          <el-select v-model="form.account_id" placeholder="选择账户" style="width: 100%">
            <el-option v-for="a in accounts" :key="a.id" :label="a.name" :value="a.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="例如：给客服机器人用" />
        </el-form-item>
        <template v-if="auth.isAdmin">
        <el-form-item label="可用模型">
          <el-switch v-model="form.allowed_all_bindings" active-text="全部对外模型" />
        </el-form-item>
        <el-form-item v-if="!form.allowed_all_bindings" label="限定模型">
          <el-select v-model="form.binding_ids" multiple placeholder="选择允许使用的绑定" style="width: 100%">
            <el-option v-for="b in bindings" :key="b.id" :label="b.public_name" :value="b.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="RPM 限制">
          <el-input-number v-model="form.rpm_limit" :min="0" :step="10" /> <span class="muted" style="margin-left: 8px">0 = 不限</span>
        </el-form-item>
        <el-form-item label="TPM 限制">
          <el-input-number v-model="form.tpm_limit" :min="0" :step="1000" /> <span class="muted" style="margin-left: 8px">0 = 不限（分钟级 token 配额）</span>
        </el-form-item>
        </template>
        <el-form-item v-if="auth.isAdmin || !form.id" label="过期时间">
          <el-date-picker v-model="expires" type="datetime" placeholder="留空 = 永不过期" style="width: 100%" value-format="YYYY-MM-DDTHH:mm:ss" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>

    <!-- 新建后一次性展示明文 Key -->
    <el-dialog v-model="secretDialog" title="API Key 已创建" width="620px" :close-on-click-modal="false">
      <el-alert type="warning" :closable="false" show-icon
        title="明文 Key 只会显示这一次，请立即复制保存" style="margin-bottom: 12px" />
      <div class="secret-box mono">{{ createdSecret }}</div>
      <template #footer>
        <el-button type="primary" @click="copySecret">复制 Key</el-button>
        <el-button @click="secretDialog = false">我已保存</el-button>
      </template>
    </el-dialog>

  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { copyText, fmtTime } from '../utils/format'

const auth = useAuthStore()
const router = useRouter()
const items = ref<any[]>([])
const accounts = ref<any[]>([])
const bindings = ref<any[]>([])
const loading = ref(false)
const saving = ref(false)
const keyword = ref('')
const dialog = ref(false)
const secretDialog = ref(false)
const createdSecret = ref('')
const expires = ref<string | null>(null)
const form = ref<any>({ id: 0, account_id: null, name: '', allowed_all_bindings: true, binding_ids: [], rpm_limit: 0, tpm_limit: 0 })

function bindingName(id: number) {
  return bindings.value.find((b) => b.id === id)?.public_name || `#${id}`
}

async function load() {
  loading.value = true
  try {
    items.value = (await api.listKeys({ keyword: keyword.value })).items || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { id: 0, account_id: auth.isAdmin ? null : auth.accountId, name: '', allowed_all_bindings: true, binding_ids: [], rpm_limit: 0, tpm_limit: 0 }
  expires.value = null
  dialog.value = true
}

function openEdit(row: any) {
  form.value = { ...row, binding_ids: [...(row.binding_ids || [])] }
  expires.value = row.expires_at ? row.expires_at.substring(0, 19) : null
  dialog.value = true
}

async function save() {
  if (!form.value.name) {
    ElMessage.warning('请填写名称')
    return
  }
  if (!form.value.id && !form.value.account_id) {
    ElMessage.warning('请选择所属账户')
    return
  }
  saving.value = true
  try {
    const body: any = {
      name: form.value.name,
      ...(auth.isAdmin ? {
      allowed_all_bindings: form.value.allowed_all_bindings,
      binding_ids: form.value.allowed_all_bindings ? [] : form.value.binding_ids,
      rpm_limit: form.value.rpm_limit || 0,
      tpm_limit: form.value.tpm_limit || 0,
      } : {}),
      ...(auth.isAdmin || !form.value.id ? {expires_at: expires.value ? new Date(expires.value).toISOString() : null}:{}),
    }
    if (form.value.id) {
      await api.updateKey(form.value.id, body)
      ElMessage.success('已保存')
    } else {
      body.account_id = form.value.account_id
      const res: any = await api.createKey(body)
      createdSecret.value = res.key
      secretDialog.value = true
    }
    dialog.value = false
    await load()
  } finally {
    saving.value = false
  }
}

async function toggle(row: any, v: boolean) {
  await api.updateKey(row.id, { enabled: v })
  row.enabled = v
  ElMessage.success(v ? '已启用' : '已禁用')
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除 Key「${row.name}」？删除后使用它的客户端将立即失效。`, '确认删除', { type: 'warning' })
  await api.deleteKey(row.id)
  ElMessage.success('已删除')
  load()
}

function gotoLogs(row: any) {
  router.push({ path: '/logs', query: { api_key_id: row.id } })
}

function copySecret() {
  copyText(createdSecret.value).then(() => ElMessage.success('已复制到剪贴板'))
}

onMounted(async () => {
  try {
    const b = auth.isAdmin ? await api.listBindings() : {items:[]}
    bindings.value = b.items || []
    if (auth.isAdmin) accounts.value = (await api.listAccounts({})).items || []
  } catch (e) {}
  load()
})
</script>

<style scoped>
.secret-box {
  background: #1f2d3d; color: #67c23a; padding: 14px; border-radius: 6px;
  font-size: 13px; word-break: break-all; user-select: all;
}
</style>
