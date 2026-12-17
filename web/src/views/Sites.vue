<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">上游站点</div>
      <div style="display:flex;gap:14px;align-items:center"><BalancePanel :site="{id:0,name:'Lua 试跑'}" sandbox /><el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>接入新站点</el-button></div>
    </div>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column prop="name" label="站点名称" min-width="150" />
        <el-table-column label="协议 / 模型能力" width="190">
          <template #default="{ row }">
            <el-tag size="small" :type="row.protocol === 'anthropic' ? 'warning' : 'success'">
              {{ row.protocol === 'anthropic' ? 'Anthropic' : 'OpenAI 兼容' }}
            </el-tag>
            <a v-if="row.protocol !== 'anthropic'" :href="'#/site-models?site='+row.id" style="margin-left:8px;color:#1768a4">Responses 设置</a>
          </template>
        </el-table-column>
        <el-table-column prop="base_url" label="Base URL" min-width="220" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.base_url }}</span></template>
        </el-table-column>
        <el-table-column label="上游 Key" width="130">
          <template #default="{ row }"><span class="mono">{{ row.api_key_hint || '未配置' }}</span></template>
        </el-table-column>
        <el-table-column label="超时" width="100">
          <template #default="{ row }">{{ (row.timeout_ms / 1000).toFixed(0) }}s</template>
        </el-table-column>
        <el-table-column label="并发上限" width="90">
          <template #default="{ row }">{{ row.max_concurrency || '不限' }}</template>
        </el-table-column>
        <el-table-column label="流式 usage 注入" width="130">
          <template #default="{ row }">
            <el-tag size="small" :type="row.inject_stream_usage ? 'success' : 'info'">
              {{ row.inject_stream_usage ? '开启' : '关闭' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="note" label="备注" min-width="120" show-overflow-tooltip />
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled" @change="(v: boolean) => toggle(row, v)" />
          </template>
        </el-table-column>
        <el-table-column label="上游余额" width="214" fixed="right">
          <template #default="{row}">
            <BalancePanel :site="row" :state="balances[row.id]" @reload="loadBalances" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="250"  fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="test(row)">测试连通性</el-button>
            <el-button link type="primary" size="small" @click="sync(row)">同步模型</el-button>
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="form.id ? '编辑站点' : '接入新站点'" width="600px">
      <el-form label-width="130px">
        <el-form-item label="站点名称" required>
          <el-input v-model="form.name" placeholder="例如：OpenAI 官方 / 某中转站" />
        </el-form-item>
        <el-form-item label="协议">
          <el-select v-model="form.protocol" style="width: 290px">
            <el-option label="OpenAI 兼容 · Chat / Responses" value="openai" />
            <el-option label="Anthropic 原生" value="anthropic" />
          </el-select>
          <span class="muted" style="margin-left: 8px">
            {{ form.protocol === 'anthropic'
              ? '支持 Messages 和 Chat，不支持 Responses'
              : '支持 POST /v1/responses。同步后在「上游模型」逐个设置 Responses 开关。' }}
          </span>
        </el-form-item>
        <el-form-item label="Base URL" required>
          <el-input v-model="form.base_url"
            :placeholder="form.protocol === 'anthropic' ? 'https://api.anthropic.com/v1' : 'https://api.openai.com/v1'" />
        </el-form-item>
        <el-form-item :label="form.id ? '上游 API Key（留空不改）' : '上游 API Key'">
          <el-input v-model="form.api_key" show-password placeholder="sk-..." />
        </el-form-item>
        <el-form-item label="超时(毫秒)">
          <el-input-number v-model="form.timeout_ms" :min="1000" :step="5000" />
        </el-form-item>
        <el-form-item label="并发上限">
          <el-input-number v-model="form.max_concurrency" :min="0" :step="5" />
          <span class="muted" style="margin-left: 8px">0 = 不限</span>
        </el-form-item>
        <el-form-item label="流式 usage 注入" v-if="form.protocol !== 'anthropic'">
          <el-switch v-model="form.inject_stream_usage" />
          <span class="muted" style="margin-left: 8px">自动注入 stream_options.include_usage（上游不认会自动去掉重试）</span>
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="form.enabled" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.note" />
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
import BalancePanel from '../components/BalancePanel.vue'
import { onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'

const items = ref<any[]>([])
const balances=ref<Record<number,any>>({})
let version=0
async function loadBalances(){
  const id=++version
  try{
    const res=await api.siteBalances()
    if(version===id)balances.value=Object.fromEntries(res.items.map((x:any)=>[x.site_id,x]))
  }catch{ /* API 已提示，保留原数据 */ }
}
const timer=setInterval(()=>{ if(!document.hidden && items.value.length)loadBalances() },60000)
onUnmounted(()=>clearInterval(timer))
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const form = ref<any>({})

async function load() {
  loading.value = true
  try {
    items.value = (await api.listSites()).items || []
    await loadBalances()
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = {
    name: '', protocol: 'openai', base_url: '', api_key: '', timeout_ms: 600000, max_concurrency: 0,
    inject_stream_usage: true, enabled: true, note: '',
  }
  dialog.value = true
}

function openEdit(row: any) {
  form.value = { ...row, protocol: row.protocol || 'openai', api_key: '' }
  dialog.value = true
}

async function save() {
  if (!form.value.name || !form.value.base_url) {
    ElMessage.warning('请填写站点名称和 Base URL')
    return
  }
  saving.value = true
  try {
    const body: any = {
      name: form.value.name,
      protocol: form.value.protocol || 'openai',
      base_url: form.value.base_url,
      timeout_ms: form.value.timeout_ms,
      max_concurrency: form.value.max_concurrency,
      // Anthropic 没有 stream_options.include_usage，固定传 false
      inject_stream_usage: (form.value.protocol || 'openai') === 'anthropic' ? false : form.value.inject_stream_usage,
      enabled: form.value.enabled,
      note: form.value.note,
      headers: form.value.headers || {},
    }
    if (form.value.api_key) body.api_key = form.value.api_key
    if (form.value.id) await api.updateSite(form.value.id, body)
    else await api.createSite(body)
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function toggle(row: any, v: boolean) {
  await api.updateSite(row.id, {
    enabled: v, name: row.name, protocol: row.protocol || 'openai',
    base_url: row.base_url, timeout_ms: row.timeout_ms,
    max_concurrency: row.max_concurrency, inject_stream_usage: row.inject_stream_usage, note: row.note,
  })
  row.enabled = v
  ElMessage.success(v ? '已启用' : '已停用')
}

async function test(row: any) {
  const res: any = await api.testSite(row.id)
  if (res.ok) ElMessage.success(`连通正常：${res.model_count} 个模型，耗时 ${res.latency_ms} ms`)
  else ElMessage.error(`连通失败：${res.error || '未知错误'}`)
}

async function sync(row: any) {
  const res: any = await api.syncSiteModels(row.id)
  ElMessage.success(`同步完成：新增 ${res.created} 个，已存在 ${res.existing} 个（共 ${res.total}）`)
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除站点「${row.name}」？其下的上游模型需先删除。`, '确认删除', { type: 'warning' })
  await api.deleteSite(row.id)
  ElMessage.success('已删除')
  load()
}

onMounted(load)
</script>
