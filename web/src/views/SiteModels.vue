<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">上游模型</div>
      <div>
        <el-select v-model="siteFilter" placeholder="全部站点" clearable style="width: 200px; margin-right: 8px" @change="load">
          <el-option v-for="s in sites" :key="s.id" :label="s.name" :value="s.id" />
        </el-select>
        <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>手工添加模型</el-button>
      </div>
    </div>

    <el-alert type="info" :closable="false" style="margin-bottom: 12px">
      这里登记的是「上游真实 model 名 + 单价」。单价单位是 <b>美元 / 百万 token</b>，缓存读/写价留空或填 0 时按输入价计算。
      可在「上游站点」里用「同步模型」批量拉取上游 /v1/models 列表。
    </el-alert>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column prop="site_name" label="站点" width="140" show-overflow-tooltip />
        <el-table-column prop="upstream_name" label="上游模型名" min-width="200" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.upstream_name }}</span></template>
        </el-table-column>
        <el-table-column label="Responses" width="130" align="center">
          <template #default="{ row }">
            <el-switch v-if="openAI(row.site_id)" :model-value="row.supports_responses"
              :loading="updating.has(row.id)" :aria-label="row.upstream_name + ' Responses'"
              @change="(v: boolean) => toggleResponses(row, v)" />
            <span v-else>不适用</span>
          </template>
        </el-table-column>
        <el-table-column prop="display_name" label="显示名" width="150" show-overflow-tooltip />
        <el-table-column label="上下文" width="100" align="right">
          <template #default="{ row }">{{ row.context_window ? fmtInt(row.context_window) : '-' }}</template>
        </el-table-column>
        <el-table-column label="输入价 /Mtok" width="120" align="right">
          <template #default="{ row }">{{ fmtUSD(row.price_in_micro, 4) }}</template>
        </el-table-column>
        <el-table-column label="输出价 /Mtok" width="120" align="right">
          <template #default="{ row }">{{ fmtUSD(row.price_out_micro, 4) }}</template>
        </el-table-column>
        <el-table-column label="缓存读 /Mtok" width="130" align="right">
          <template #default="{ row }">{{ fmtUSD(row.price_cache_read_micro, 4) }}</template>
        </el-table-column>
        <el-table-column label="缓存写 /Mtok" width="130" align="right">
          <template #default="{ row }">{{ fmtUSD(row.price_cache_write_micro, 4) }}</template>
        </el-table-column>
        <el-table-column label="能力" width="120">
          <template #default="{ row }">
            <el-tag v-if="row.supports_stream" size="small" type="info">流式</el-tag>

          </template>
        </el-table-column>
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled" @change="(v: boolean) => toggle(row, v)" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="185" fixed="right">
          <template #default="{ row }">
            <ModelProbe :model="row" :open-ai="openAI(row.site_id)" />
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog" :title="form.id ? '编辑上游模型' : '添加上游模型'" width="600px">
      <el-form label-width="150px">
        <el-form-item v-if="!form.id" label="所属站点" required>
          <el-select v-model="form.site_id" placeholder="选择站点" style="width: 100%">
            <el-option v-for="s in sites" :key="s.id" :label="s.name" :value="s.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="上游模型名" required>
          <el-input v-model="form.upstream_name" placeholder="必须是上游能识别的真实 model 名，如 gpt-4o-2024-11-20" />
        </el-form-item>
        <el-form-item label="显示名">
          <el-input v-model="form.display_name" />
        </el-form-item>
        <el-form-item label="上下文窗口">
          <el-input-number v-model="form.context_window" :min="0" :step="1000" />
        </el-form-item>
        <el-form-item label="输入价 $/Mtok">
          <el-input-number v-model="form.price_in_usd" :min="0" :step="0.1" :precision="4" />
        </el-form-item>
        <el-form-item label="输出价 $/Mtok">
          <el-input-number v-model="form.price_out_usd" :min="0" :step="0.1" :precision="4" />
        </el-form-item>
        <el-form-item label="缓存读价 $/Mtok">
          <el-input-number v-model="form.price_cache_read_usd" :min="0" :step="0.1" :precision="4" />
        </el-form-item>
        <el-form-item label="缓存写价 $/Mtok">
          <el-input-number v-model="form.price_cache_write_usd" :min="0" :step="0.1" :precision="4" />
        </el-form-item>
        <el-form-item label="能力">
          <el-checkbox v-model="form.supports_stream">支持流式</el-checkbox>
          <el-checkbox v-if="openAI(form.site_id)" v-model="form.supports_responses">支持 /v1/responses</el-checkbox>
        </el-form-item>
        <el-form-item label="启用">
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
import ModelProbe from '../components/ModelProbe.vue'
import { useRoute } from 'vue-router'
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { fmtInt, fmtUSD, fromMicro, toMicro } from '../utils/format'

const items = ref<any[]>([])
const sites = ref<any[]>([])
const siteFilter = ref<number | null>(Number(useRoute().query.site) || null)
const updating = ref(new Set<number>())
function openAI(id: number) {
  return sites.value.some(s => s.id === id && s.protocol !== 'anthropic')
}
async function toggleResponses(row: any, value: boolean) {
  updating.value.add(row.id)
  try {
    await api.updateSiteModel(row.id, { ...row, supports_responses: value })
    row.supports_responses = value
    ElMessage.success(value ? '已启用 /v1/responses' : '已关闭 /v1/responses')
  } finally {
    updating.value.delete(row.id)
  }
}
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const form = ref<any>({})

async function load() {
  loading.value = true
  try {
    items.value = (await api.listSiteModels(siteFilter.value ? { site_id: siteFilter.value } : {})).items || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = {
    site_id: siteFilter.value || null, upstream_name: '', display_name: '', context_window: 0,
    price_in_usd: 0, price_out_usd: 0, price_cache_read_usd: 0, price_cache_write_usd: 0,
    supports_stream: true, supports_responses: true, enabled: true,
  }
  dialog.value = true
}

function openEdit(row: any) {
  form.value = {
    ...row,
    price_in_usd: fromMicro(row.price_in_micro),
    price_out_usd: fromMicro(row.price_out_micro),
    price_cache_read_usd: fromMicro(row.price_cache_read_micro),
    price_cache_write_usd: fromMicro(row.price_cache_write_micro),
  }
  dialog.value = true
}

async function save() {
  if (!form.value.id && !form.value.site_id) {
    ElMessage.warning('请选择站点')
    return
  }
  if (!form.value.upstream_name) {
    ElMessage.warning('请填写上游模型名')
    return
  }
  saving.value = true
  try {
    const body: any = {
      site_id: form.value.site_id, upstream_name: form.value.upstream_name,
      display_name: form.value.display_name, context_window: form.value.context_window || 0,
      price_in_micro: toMicro(form.value.price_in_usd), price_out_micro: toMicro(form.value.price_out_usd),
      price_cache_read_micro: toMicro(form.value.price_cache_read_usd), price_cache_write_micro: toMicro(form.value.price_cache_write_usd),
      supports_stream: form.value.supports_stream, supports_responses: openAI(form.value.site_id) && form.value.supports_responses, enabled: form.value.enabled,
    }
    if (form.value.id) await api.updateSiteModel(form.value.id, body)
    else await api.createSiteModel(body)
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function toggle(row: any, v: boolean) {
  await api.updateSiteModel(row.id, { ...row, enabled: v })
  row.enabled = v
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除上游模型「${row.upstream_name}」？`, '确认删除', { type: 'warning' })
  await api.deleteSiteModel(row.id)
  ElMessage.success('已删除')
  load()
}

onMounted(async () => {
  try {
    sites.value = (await api.listSites()).items || []
  } catch (e) {}
  load()
})
</script>
