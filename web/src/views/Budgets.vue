<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">预算控制</div>
      <div v-if="auth.isAdmin">
        <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>新建预算</el-button>
      </div>
    </div>

    <el-alert type="info" :closable="false" style="margin-bottom: 12px">
      预算维度：平台全局 / 账户 / API Key / 对外模型（绑定）/ 上游站点，周期支持总额、每日、每月。
      价格口径：<b>全局与站点</b>按上游成本价扣减，<b>账户 / Key / 模型</b>按对外售价扣减。
      计量单位支持 <b>微美元金额</b> 与 <b>token 数</b>（token 口径按 prompt+completion 计）。
    </el-alert>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column label="维度" width="110">
          <template #default="{ row }">
            <el-tag size="small" :type="scopeTag(row.scope)">{{ scopeLabel(row.scope) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="作用对象" min-width="160">
          <template #default="{ row }">{{ row.scope === 'global' ? '整个平台' : row.scope_name || `#${row.scope_id}` }}</template>
        </el-table-column>
        <el-table-column label="周期" width="90">
          <template #default="{ row }">{{ periodLabel(row.period) }}</template>
        </el-table-column>
        <el-table-column label="计量" width="80">
          <template #default="{ row }">
            <el-tag size="small" :type="row.unit === 'tokens' ? 'warning' : 'info'">{{ row.unit === 'tokens' ? 'token' : '金额' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="上限" width="140" align="right">
          <template #default="{ row }">{{ fmtLimit(row) }}</template>
        </el-table-column>
        <el-table-column label="已用" width="140" align="right">
          <template #default="{ row }">{{ fmtUsed(row) }}</template>
        </el-table-column>
        <el-table-column label="预留中" width="120" align="right">
          <template #default="{ row }">{{ fmtReserved(row) }}</template>
        </el-table-column>
        <el-table-column label="使用进度" min-width="200">
          <template #default="{ row }">
            <el-progress :percentage="percent(row)" :status="percent(row) >= 90 ? 'exception' : percent(row) > 70 ? 'warning' : 'success'" :stroke-width="14" />
          </template>
        </el-table-column>
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled" :disabled="!auth.isAdmin" @change="(v: boolean) => toggle(row, v)" />
          </template>
        </el-table-column>
        <el-table-column prop="note" label="备注" min-width="120" show-overflow-tooltip />
        <el-table-column v-if="auth.isAdmin" label="操作" width="130" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="form.id ? '编辑预算' : '新建预算'" width="520px">
      <el-form label-width="110px">
        <el-form-item label="预算维度" required>
          <el-select v-model="form.scope" :disabled="!!form.id" style="width: 100%" @change="form.scope_id = null">
            <el-option label="平台全局" value="global" />
            <el-option label="账户" value="account" />
            <el-option label="API Key" value="key" />
            <el-option label="对外模型（绑定）" value="binding" />
            <el-option label="上游站点" value="site" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="form.scope !== 'global'" label="作用对象" required>
          <el-select v-model="form.scope_id" filterable placeholder="请选择" style="width: 100%">
            <el-option v-for="o in scopeOptions" :key="o.id" :label="o.name" :value="o.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="周期" required>
          <el-select v-model="form.period" :disabled="!!form.id" style="width: 100%">
            <el-option label="总额（累计）" value="total" />
            <el-option label="每日" value="day" />
            <el-option label="每月" value="month" />
          </el-select>
        </el-form-item>
        <el-form-item label="计量单位">
          <el-select v-model="form.unit" style="width: 160px">
            <el-option label="金额（微美元）" value="micro" />
            <el-option label="token 数" value="tokens" />
          </el-select>
          <span class="muted" style="margin-left: 8px">token 口径按 prompt + completion 计</span>
        </el-form-item>
        <el-form-item :label="form.unit === 'tokens' ? '上限（token）' : '上限（美元）'" required>
          <el-input-number v-if="form.unit === 'tokens'" v-model="form.limit_value" :min="1" :step="100000" :precision="0" style="width: 220px" />
          <el-input-number v-else v-model="form.limit_value" :min="0.0001" :step="1" :precision="4" style="width: 220px" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.note" />
        </el-form-item>
        <el-form-item v-if="form.id" label="启用">
          <el-switch v-model="form.enabled" />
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
import { computed, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { fmtInt, fmtUSD, fromMicro, toMicro } from '../utils/format'

const auth = useAuthStore()
const items = ref<any[]>([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const form = ref<any>({ id: 0, scope: 'key', scope_id: null, period: 'total', unit: 'micro', limit_value: 10, note: '', enabled: true })

const accounts = ref<any[]>([])
const keys = ref<any[]>([])
const bindings = ref<any[]>([])
const sites = ref<any[]>([])

const scopeOptions = computed(() => {
  switch (form.value.scope) {
    case 'account': return accounts.value.map((a) => ({ id: a.id, name: a.name }))
    case 'key': return keys.value.map((k) => ({ id: k.id, name: `${k.name} (${k.key_prefix}…)` }))
    case 'binding': return bindings.value.map((b) => ({ id: b.id, name: b.public_name }))
    case 'site': return sites.value.map((s) => ({ id: s.id, name: s.name }))
    default: return []
  }
})

function scopeLabel(s: string) {
  return { global: '全局', account: '账户', key: 'API Key', binding: '模型', site: '站点' }[s] || s
}
function scopeTag(s: string): any {
  return { global: 'danger', account: 'warning', key: 'primary', binding: 'success', site: 'info' }[s] || 'info'
}
function periodLabel(p: string) {
  return { total: '总额', day: '每日', month: '每月' }[p] || p
}
function isTokens(row: any) {
  return row.unit === 'tokens'
}
function fmtByUnit(row: any, micro: number, tokens: number) {
  return isTokens(row) ? `${fmtInt(tokens)} tokens` : fmtUSD(micro)
}
function fmtLimit(row: any) {
  return fmtByUnit(row, row.limit_micro, row.limit_micro)
}
function fmtUsed(row: any) {
  return fmtByUnit(row, row.used_micro, row.used_tokens)
}
function fmtReserved(row: any) {
  return fmtByUnit(row, row.reserved_micro, row.reserved_tokens)
}
function percent(row: any) {
  const used = isTokens(row)
    ? Number(row.used_tokens || 0) + Number(row.reserved_tokens || 0)
    : Number(row.used_micro || 0) + Number(row.reserved_micro || 0)
  const limit = Number(row.limit_micro || 0)
  if (!limit) return 0
  return Math.min(100, Math.round((used / limit) * 100))
}

async function load() {
  loading.value = true
  try {
    items.value = (await api.listBudgets()).items || []
  } finally {
    loading.value = false
  }
}

async function loadRefs() {
  if (!auth.isAdmin) return
  try {
    const [a, k, b, s] = await Promise.all([
      api.listAccounts({}), api.listKeys({}), api.listBindings(), api.listSites(),
    ])
    accounts.value = a.items || []
    keys.value = k.items || []
    bindings.value = b.items || []
    sites.value = s.items || []
  } catch (e) {}
}

function openCreate() {
  form.value = { id: 0, scope: 'key', scope_id: null, period: 'total', unit: 'micro', limit_value: 10, note: '', enabled: true }
  dialog.value = true
}

function openEdit(row: any) {
  form.value = {
    id: row.id, scope: row.scope, scope_id: row.scope_id, period: row.period,
    unit: row.unit || 'micro',
    limit_value: row.unit === 'tokens' ? row.limit_micro : fromMicro(row.limit_micro),
    note: row.note, enabled: row.enabled,
  }
  dialog.value = true
}

async function save() {
  if (form.value.scope !== 'global' && !form.value.scope_id) {
    ElMessage.warning('请选择作用对象')
    return
  }
  saving.value = true
  try {
    const limit = form.value.unit === 'tokens' ? Math.round(Number(form.value.limit_value)) : toMicro(form.value.limit_value)
    if (form.value.id) {
      await api.updateBudget(form.value.id, { limit_micro: limit, unit: form.value.unit, enabled: form.value.enabled, note: form.value.note })
    } else {
      await api.createBudget({
        scope: form.value.scope,
        scope_id: form.value.scope === 'global' ? 0 : form.value.scope_id,
        period: form.value.period,
        unit: form.value.unit,
        limit_micro: limit,
        note: form.value.note,
        enabled: true,
      })
    }
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function toggle(row: any, v: boolean) {
  await api.updateBudget(row.id, { limit_micro: row.limit_micro, unit: row.unit, enabled: v, note: row.note })
  row.enabled = v
  ElMessage.success(v ? '已启用' : '已停用')
}

async function remove(row: any) {
  await ElMessageBox.confirm('删除该预算后对应维度将不再受限，确定继续？', '确认删除', { type: 'warning' })
  await api.deleteBudget(row.id)
  ElMessage.success('已删除')
  load()
}

onMounted(async () => {
  await loadRefs()
  load()
})
</script>
