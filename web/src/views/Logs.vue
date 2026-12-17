<template>
  <div class="page">
    <div class="filters">
      <el-date-picker v-model="range" type="daterange" value-format="YYYY-MM-DD" range-separator="~"
        start-placeholder="开始日期" end-placeholder="结束日期" @change="reload" style="width: 240px" />
      <el-select v-if="auth.isAdmin" v-model="query.account_id" placeholder="全部账户" clearable filterable style="width: 150px" @change="reload">
        <el-option v-for="a in accounts" :key="a.id" :label="a.name" :value="a.id" />
      </el-select>
      <el-select v-model="query.api_key_id" placeholder="全部 Key" clearable filterable style="width: 170px" @change="reload">
        <el-option v-for="k in keys" :key="k.id" :label="`${k.name} (${k.key_prefix}…)`" :value="k.id" />
      </el-select>
      <el-select v-model="query.binding_id" placeholder="全部模型" clearable filterable style="width: 150px" @change="reload">
        <el-option v-for="b in bindings" :key="b.id" :label="b.public_name" :value="b.id" />
      </el-select>
      <el-select v-model="query.status" placeholder="状态" clearable style="width: 110px" @change="reload">
        <el-option label="成功" value="success" />
        <el-option label="失败" value="error" />
      </el-select>
      <el-select v-model="query.endpoint" placeholder="接口" clearable style="width: 150px" @change="reload">
        <el-option label="chat.completions" value="chat.completions" />
        <el-option label="responses" value="responses" />
        <el-option label="embeddings" value="embeddings" />
        <el-option label="completions" value="completions" />
      </el-select>
      <el-input v-model="query.request_id" placeholder="request_id" clearable style="width: 200px" @keyup.enter="reload" />
      <el-button type="primary" :loading="loading" @click="reload">查询</el-button>
      <el-button @click="reset">重置</el-button>
    </div>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small" @row-click="openDetail" style="cursor: pointer">
        <el-table-column label="时间" width="160">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column prop="request_id" label="请求 ID" width="170" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.request_id }}</span></template>
        </el-table-column>
        <el-table-column prop="account_name" label="账户" width="110" show-overflow-tooltip />
        <el-table-column prop="key_name" label="Key" width="110" show-overflow-tooltip />
        <el-table-column prop="requested_model" label="对外模型" width="130" show-overflow-tooltip />
        <el-table-column prop="upstream_model" label="上游模型" width="140" show-overflow-tooltip />
        <el-table-column label="接口" width="130">
          <template #default="{ row }">
            {{ row.endpoint }}<el-tag v-if="row.stream" size="small" type="info" style="margin-left: 4px">流</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="80">
          <template #default="{ row }">
            <el-tag :type="row.status_code < 400 && !row.error_code ? 'success' : 'danger'" size="small">
              {{ row.status_code }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="输入" width="80" align="right">
          <template #default="{ row }">{{ fmtInt(row.prompt_tokens) }}</template>
        </el-table-column>
        <el-table-column label="输出" width="80" align="right">
          <template #default="{ row }">{{ fmtInt(row.completion_tokens) }}</template>
        </el-table-column>
        <el-table-column label="缓存" width="80" align="right">
          <template #default="{ row }">{{ fmtInt(row.cached_tokens) }}</template>
        </el-table-column>
        <el-table-column label="成本" width="100" align="right">
          <template #default="{ row }">{{ fmtUSD(row.cost_micro) }}</template>
        </el-table-column>
        <el-table-column label="扣费" width="100" align="right">
          <template #default="{ row }">{{ fmtUSD(row.charged_micro) }}</template>
        </el-table-column>
        <el-table-column label="延迟" width="90" align="right">
          <template #default="{ row }">{{ fmtMs(row.latency_ms) }}</template>
        </el-table-column>
        <el-table-column label="首字" width="80" align="right">
          <template #default="{ row }">{{ row.ttft_ms ? fmtMs(row.ttft_ms) : '-' }}</template>
        </el-table-column>
      </el-table>

      <div style="display: flex; justify-content: flex-end; margin-top: 12px">
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="total"
          :page-sizes="[20, 50, 100, 200]"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="load"
          @size-change="reload"
        />
      </div>
    </div>

    <el-drawer v-model="drawer" title="请求详情" size="520px">
      <div v-if="detail" class="kv">
        <div class="k">请求 ID</div><div class="mono">{{ detail.request_id }}</div>
        <div class="k">时间</div><div>{{ fmtTime(detail.created_at) }}</div>
        <div class="k">状态码</div><div>{{ detail.status_code }}<span v-if="detail.upstream_status"> （上游 {{ detail.upstream_status }}）</span></div>
        <div class="k">错误</div><div>{{ detail.error_code || '-' }} {{ detail.error_message }}</div>
        <div class="k">接口</div><div>{{ detail.endpoint }}{{ detail.stream ? '（流式）' : '' }}</div>
        <div class="k">对外模型</div><div>{{ detail.requested_model }}</div>
        <div class="k">上游模型</div><div>{{ detail.upstream_model || '-' }}</div>
        <div class="k">账户</div><div>{{ detail.account_name || detail.account_id }}</div>
        <div class="k">API Key</div><div>{{ detail.key_name || detail.api_key_id }}</div>
        <div class="k">绑定 / 站点</div><div>{{ detail.binding_name || detail.binding_id }} / {{ detail.site_name || detail.site_id }}</div>
        <div class="k">输入 Token</div><div>{{ fmtInt(detail.prompt_tokens) }}</div>
        <div class="k">输出 Token</div><div>{{ fmtInt(detail.completion_tokens) }}</div>
        <div class="k">总 Token</div><div>{{ fmtInt(detail.total_tokens) }}</div>
        <div class="k">缓存命中 Token</div><div>{{ fmtInt(detail.cached_tokens) }}</div>
        <div class="k">缓存写入 Token</div><div>{{ fmtInt(detail.cache_write_tokens) }}</div>
        <div class="k">思维链 Token</div><div>{{ fmtInt(detail.reasoning_tokens) }}</div>
        <div class="k">用量是否估算</div><div>{{ detail.usage_estimated ? '是（上游未返回 usage）' : '否' }}</div>
        <div class="k">上游成本</div><div>{{ fmtUSD(detail.cost_micro) }}</div>
        <div class="k">对外扣费</div><div>{{ fmtUSD(detail.charged_micro) }}</div>
        <div class="k">总延迟</div><div>{{ fmtMs(detail.latency_ms) }}</div>
        <div class="k">首字延迟</div><div>{{ detail.ttft_ms ? fmtMs(detail.ttft_ms) : '-' }}</div>
        <div class="k">客户端 IP</div><div>{{ detail.client_ip }}</div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { fmtInt, fmtMs, fmtTime, fmtUSD } from '../utils/format'

const auth = useAuthStore()
const route = useRoute()
const loading = ref(false)
const items = ref<any[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(50)
const range = ref<[string, string] | null>(null)
const accounts = ref<any[]>([])
const keys = ref<any[]>([])
const bindings = ref<any[]>([])
const query = ref<any>({ account_id: null, api_key_id: null, binding_id: null, status: '', endpoint: '', request_id: '' })
const drawer = ref(false)
const detail = ref<any>(null)

function params() {
  const p: any = { page: page.value, page_size: pageSize.value }
  if (range.value?.length === 2) {
    p.from = range.value[0] + 'T00:00:00'
    p.to = range.value[1] + 'T23:59:59'
  }
  for (const k of ['account_id', 'api_key_id', 'binding_id', 'status', 'endpoint', 'request_id']) {
    if (query.value[k]) p[k] = query.value[k]
  }
  return p
}

async function load() {
  loading.value = true
  try {
    const res: any = await api.listLogs(params())
    items.value = res.items || []
    total.value = res.total || 0
  } finally {
    loading.value = false
  }
}

function reload() {
  page.value = 1
  load()
}

function reset() {
  query.value = { account_id: null, api_key_id: null, binding_id: null, status: '', endpoint: '', request_id: '' }
  const end = new Date()
  const start = new Date()
  start.setDate(start.getDate() - 6)
  const fmt = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  range.value = [fmt(start), fmt(end)]
  reload()
}

function openDetail(row: any) {
  detail.value = row
  drawer.value = true
}

onMounted(async () => {
  // 支持从「账户 / Key」页面带参数跳转过来
  if (route.query.api_key_id) query.value.api_key_id = Number(route.query.api_key_id)
  if (route.query.account_id) query.value.account_id = Number(route.query.account_id)
  const end = new Date()
  const start = new Date()
  start.setDate(start.getDate() - 6)
  const fmt = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  range.value = [fmt(start), fmt(end)]
  try {
    const [k, b] = await Promise.all([api.listKeys({}), api.listBindings().catch(() => ({ items: [] }))])
    keys.value = k.items || []
    bindings.value = b.items || []
    if (auth.isAdmin) {
      const a = await api.listAccounts({})
      accounts.value = a.items || []
    }
  } catch (e) {}
  load()
})
</script>
