<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">账户</div>
      <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>新建账户</el-button>
    </div>

    <el-alert type="info" :closable="false" style="margin-bottom: 12px">
      账户是租户单位：一个账户可以创建多个 API Key，共享账户余额和账户级预算，用量单独统计；
      给外部使用时可为该账户建一个 role=account 的控制台用户，对方登录后只能看到自己账户的 Key / 用量 / 预算。
    </el-alert>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column prop="id" label="ID" width="70" />
        <el-table-column prop="name" label="账户名称" min-width="160" />
        <el-table-column label="账户限制" min-width="148">
          <template #default="{row}">
            {{ row.policy?.restricted ? '限定 '+(row.policy.binding_ids?.length || 0)+' 个模型' : '全部已发布模型' }}
            <div class="muted">RPM {{ row.policy?.rpm || '不限' }} · TPM {{ row.policy?.tpm || '不限' }}</div>
          </template>
        </el-table-column>
        <el-table-column prop="slug" label="标识(slug)" width="150">
          <template #default="{ row }"><span class="mono">{{ row.slug }}</span></template>
        </el-table-column>
        <el-table-column prop="note" label="备注" min-width="160" show-overflow-tooltip />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="row.status === 1 ? 'success' : 'danger'" size="small">{{ row.status === 1 ? '启用' : '停用' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="创建时间" width="160">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="计费" width="90"><template #default="{ row }">{{ row.prepaid ? "预付费" : "后付费" }}</template></el-table-column>
        <el-table-column label="余额" width="120"><template #default="{ row }">{{ fmtUSD(row.balance_micro) }}</template></el-table-column>
        <el-table-column label="操作" width="375" fixed="right">
          <template #default="{ row }">
            <a :href="'#/users?account='+row.id" style="margin-right:10px;color:#087c77">开通登录</a>
            <el-button link type="primary" size="small" @click="openTopUp(row)">充值</el-button>
            <el-button link type="primary" size="small" @click="openLedger(row)">账本</el-button>
            <el-button link type="primary" size="small" @click="gotoLogs(row)">查看用量</el-button>
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="form.id ? '编辑账户' : '新建账户'" width="500px">
      <el-form label-width="110px">
        <el-form-item label="账户名称" required><el-input v-model="form.name" /></el-form-item>
        <el-form-item label="标识(slug)" required><el-input v-model="form.slug" placeholder="英文小写+数字/短横线" /></el-form-item>
        <el-form-item label="状态">
          <el-switch v-model="form.status" :active-value="1" :inactive-value="0" active-text="启用" inactive-text="停用" />
        </el-form-item>
        <el-form-item label="预付费"><el-switch v-model="form.prepaid" /></el-form-item>
        <template v-if="form.policy">
          <el-form-item label="限制模型"><el-switch v-model="form.policy.restricted" /></el-form-item>
          <el-form-item v-if="form.policy.restricted" label="允许的模型">
            <el-select multiple filterable v-model="form.policy.binding_ids" placeholder="留空将禁止所有模型">
              <el-option v-for="b in bindings" :key="b.id" :value="b.id" :label="b.public_name" />
            </el-select>
            <small v-if="!form.policy.binding_ids.length">当前所有 Key 都将无法调用模型</small>
          </el-form-item>
          <el-form-item label="每分钟请求"><el-input-number v-model="form.policy.rpm" :min="0" :max="1000000000" :precision="0" /> RPM</el-form-item>
          <el-form-item label="每分钟 Token"><el-input-number v-model="form.policy.tpm" :min="0" :max="1000000000" :precision="0" /> TPM</el-form-item>
          <el-form-item><small>所有新旧 Key 共享账户限额，0 表示该项不限。单把 Key 仍受自身限制。</small></el-form-item>
        </template>
        <el-form-item label="备注"><el-input v-model="form.note" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>
    <!-- 充值 / 调整余额 -->
    <el-dialog v-model="topupDialog" title="余额充值 / 调整" width="480px">
      <el-form label-width="110px">
        <el-form-item label="账户">
          <span>{{ topupRow?.name }}</span>
          <span class="muted" style="margin-left: 8px">当前余额 {{ fmtUSD(topupRow?.balance_micro) }}</span>
        </el-form-item>
        <el-form-item label="金额（美元）" required>
          <el-input-number v-model="topupForm.amount_usd" :step="1" :precision="4" style="width: 220px" />
          <span class="muted" style="margin-left: 8px">正数=充值，负数=扣减（不会扣成负数）</span>
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="topupForm.note" placeholder="例如：2026-01 预付款" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="topupDialog = false">取消</el-button>
        <el-button type="primary" :loading="topupSaving" @click="submitTopUp">提交</el-button>
      </template>
    </el-dialog>

    <!-- 账本 -->
    <el-dialog v-model="ledgerDialog" :title="`账本 · ${ledgerRow?.name || ''}`" width="820px">
      <div style="margin-bottom: 10px">
        当前余额：<b class="mono">{{ fmtUSD(ledgerBalance) }}</b>
        <span class="muted" style="margin-left: 10px">共 {{ ledgerTotal }} 条</span>
      </div>
      <el-table :data="ledgerItems" v-loading="ledgerLoading" size="small" max-height="420">
        <el-table-column label="时间" width="160">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="类型" width="90">
          <template #default="{ row }">
            <el-tag size="small" :type="ledgerTag(row.reason)">{{ ledgerLabel(row.reason) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="变动" width="120" align="right">
          <template #default="{ row }">
            <span class="mono" :style="{ color: row.delta_micro >= 0 ? '#67c23a' : '#f56c6c' }">
              {{ (row.delta_micro >= 0 ? '+' : '') + fmtUSD(row.delta_micro) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="变动后余额" width="120" align="right">
          <template #default="{ row }"><span class="mono">{{ fmtUSD(row.balance_after_micro) }}{{ row.legacy_key_snapshot ? "（旧 Key）" : "" }}</span></template>
        </el-table-column>
        <el-table-column label="关联请求" width="180">
          <template #default="{ row }"><span class="mono muted">{{ row.ref_request_id || '-' }}</span></template>
        </el-table-column>
        <el-table-column prop="note" label="备注" min-width="120" show-overflow-tooltip />
        <el-table-column prop="actor" label="操作人" width="90" />
      </el-table>
      <div style="margin-top: 10px; text-align: right">
        <el-pagination layout="prev, pager, next" size="small" :total="ledgerTotal" :page-size="ledgerPageSize"
          :current-page="ledgerPage" @current-change="onLedgerPage" />
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { fmtTime, fmtUSD } from '../utils/format'

const router = useRouter()
const items = ref<any[]>([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const form = ref<any>({})

async function load() {
  loading.value = true
  try {
    items.value = (await api.listAccounts({})).items || []
  } finally {
    loading.value = false
  }
}

const bindings=ref<any[]>([])
function preparePolicy(row:any){
  form.value.policy={restricted:!!row?.restricted,binding_ids:[...(row?.binding_ids||[])],rpm:row?.rpm||0,tpm:row?.tpm||0}
  api.listBindings().then(res=>{bindings.value=res.items||[]}).catch(()=>{bindings.value=[]})
}
function openCreate() {
  form.value = { name: '', slug: '', note: '', status: 1, prepaid: false }
  preparePolicy(null)
  dialog.value = true
}

function openEdit(row: any) {
  form.value = { ...row, status: row.status === 1 ? 1 : 0, prepaid: Boolean(row.prepaid) }
  preparePolicy(row.policy)
  dialog.value = true
}

async function save() {
  if (!form.value.name || !form.value.slug) {
    ElMessage.warning('请填写账户名称和标识')
    return
  }
  saving.value = true
  try {
    if (form.value.id) await api.updateAccount(form.value.id, form.value)
    else await api.createAccount(form.value)
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除账户「${row.name}」？`, '确认删除', { type: 'warning' })
  await api.deleteAccount(row.id)
  ElMessage.success('已删除')
  load()
}

function gotoLogs(row: any) {
  router.push({ path: '/logs', query: { account_id: row.id } })
}

// 充值
const topupDialog = ref(false)
const topupRow = ref<any>(null)
const topupSaving = ref(false)
const topupForm = ref<any>({ amount_usd: 10, note: '' })

// 账本
const ledgerDialog = ref(false)
const ledgerRow = ref<any>(null)
const ledgerItems = ref<any[]>([])
const ledgerTotal = ref(0)
const ledgerBalance = ref(0)
const ledgerPage = ref(1)
const ledgerPageSize = 20
const ledgerLoading = ref(false)

// ---------- 充值 ----------
function openTopUp(row: any) {
  topupRow.value = row
  topupForm.value = { amount_usd: 10, note: '' }
  topupDialog.value = true
}

async function submitTopUp() {
  const usd = Number(topupForm.value.amount_usd || 0)
  if (!usd) {
    ElMessage.warning('金额不能为 0')
    return
  }
  topupSaving.value = true
  try {
    const res: any = await api.topUpAccount(topupRow.value.id, {
      amount_micro: Math.round(usd * 1_000_000),
      note: topupForm.value.note || '',
    })
    ElMessage.success(`已提交，当前余额 ${fmtUSD(res.balance_micro)}`)
    topupDialog.value = false
    await load()
  } finally {
    topupSaving.value = false
  }
}

// ---------- 账本 ----------
function ledgerLabel(r: string) {
  return { topup: '充值', adjust: '调整', usage: '用量', refund: '退款' }[r] || r
}
function ledgerTag(r: string): any {
  return { topup: 'success', adjust: 'warning', usage: 'primary', refund: 'info' }[r] || 'info'
}

async function loadLedger() {
  if (!ledgerRow.value) return
  ledgerLoading.value = true
  try {
    const res: any = await api.accountLedger(ledgerRow.value.id, { page: ledgerPage.value, page_size: ledgerPageSize })
    ledgerItems.value = res.items || []
    ledgerTotal.value = res.total || 0
    ledgerBalance.value = res.balance_micro || 0
  } finally {
    ledgerLoading.value = false
  }
}

function openLedger(row: any) {
  ledgerRow.value = row
  ledgerPage.value = 1
  ledgerItems.value = []
  ledgerDialog.value = true
  loadLedger()
}

function onLedgerPage(p: number) {
  ledgerPage.value = p
  loadLedger()
}

onMounted(load)
</script>
