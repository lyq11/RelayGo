<template>
  <div class="page">
    <div class="filters">
      <el-radio-group v-model="dimension" @change="load">
        <el-radio-button label="binding">按模型</el-radio-button>
        <el-radio-button label="key">按 Key</el-radio-button>
        <el-radio-button v-if="auth.isAdmin" label="account">按账户</el-radio-button>
        <el-radio-button v-if="auth.isAdmin" label="site">按站点</el-radio-button>
        <el-radio-button label="endpoint">按接口</el-radio-button>
      </el-radio-group>
      <el-date-picker v-model="range" type="daterange" value-format="YYYY-MM-DD" range-separator="~"
        start-placeholder="开始" end-placeholder="结束" @change="load" style="width: 240px" />
      <el-select v-if="auth.isAdmin" v-model="accountId" placeholder="全部账户" clearable style="width: 170px" @change="load">
        <el-option v-for="a in accounts" :key="a.id" :label="a.name" :value="a.id" />
      </el-select>
      <el-button type="primary" :loading="loading" @click="load">查询</el-button>
      <el-button :disabled="!rows.length" @click="exportCSV">导出 CSV</el-button>
    </div>

    <div class="card">
      <EChart :option="barOption" height="280px" />
    </div>

    <div class="card" style="margin-top: 14px">
      <el-table :data="rows" v-loading="loading" size="small" show-summary :summary-method="summary" max-height="560">
        <el-table-column prop="name" label="名称" min-width="180">
          <template #default="{ row }">{{ row.name || `#${row.id}` }}</template>
        </el-table-column>
        <el-table-column label="请求数" width="100" align="right">
          <template #default="{ row }">{{ fmtInt(row.requests) }}</template>
        </el-table-column>
        <el-table-column label="失败数" width="90" align="right">
          <template #default="{ row }">{{ fmtInt(row.errors) }}</template>
        </el-table-column>
        <el-table-column label="输入 Token" width="120" align="right">
          <template #default="{ row }">{{ fmtInt(row.prompt_tokens) }}</template>
        </el-table-column>
        <el-table-column label="输出 Token" width="120" align="right">
          <template #default="{ row }">{{ fmtInt(row.completion_tokens) }}</template>
        </el-table-column>
        <el-table-column label="缓存命中" width="120" align="right">
          <template #default="{ row }">{{ fmtInt(row.cached_tokens) }}</template>
        </el-table-column>
        <el-table-column label="上游成本" width="110" align="right">
          <template #default="{ row }">{{ fmtUSD(row.cost_micro) }}</template>
        </el-table-column>
        <el-table-column label="对外扣费" width="110" align="right">
          <template #default="{ row }">{{ fmtUSD(row.charged_micro) }}</template>
        </el-table-column>
        <el-table-column label="平均延迟" width="110" align="right">
          <template #default="{ row }">{{ fmtMs(row.avg_latency_ms) }}</template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { fmtInt, fmtMs, fmtUSD } from '../utils/format'
import EChart from '../components/EChart.vue'

const auth = useAuthStore()
const dimension = ref('binding')
const range = ref<[string, string] | null>(null)
const accountId = ref<number | null>(null)
const accounts = ref<any[]>([])
const rows = ref<any[]>([])
const loading = ref(false)

function params() {
  const p: any = { dimension: dimension.value }
  if (range.value?.length === 2) {
    p.from = range.value[0] + 'T00:00:00'
    p.to = range.value[1] + 'T23:59:59'
  }
  if (accountId.value) p.account_id = accountId.value
  return p
}

async function load() {
  loading.value = true
  try {
    const res: any = await api.statsBreakdown(params())
    rows.value = res.rows || []
  } finally {
    loading.value = false
  }
}

function summary({ columns }: any) {
  const sumable = ['requests', 'errors', 'prompt_tokens', 'completion_tokens', 'cached_tokens']
  return columns.map((col: any, idx: number) => {
    if (idx === 0) return '合计'
    const prop = col.property
    if (prop && sumable.includes(prop)) return fmtInt(rows.value.reduce((s, r) => s + Number(r[prop] || 0), 0))
    if (prop === 'cost_micro') return fmtUSD(rows.value.reduce((s, r) => s + Number(r.cost_micro || 0), 0))
    if (prop === 'charged_micro') return fmtUSD(rows.value.reduce((s, r) => s + Number(r.charged_micro || 0), 0))
    return ''
  })
}

const barOption = computed(() => {
  const top = [...rows.value].sort((a, b) => b.requests - a.requests).slice(0, 12)
  return {
    tooltip: { trigger: 'axis' },
    legend: { data: ['请求数', '成本'] },
    grid: { left: 60, right: 60, top: 44, bottom: 60 },
    xAxis: { type: 'category', data: top.map((r) => r.name || `#${r.id}`), axisLabel: { rotate: 30, interval: 0 } },
    yAxis: [
      { type: 'value', name: '请求数' },
      { type: 'value', name: '成本', axisLabel: { formatter: (v: number) => `$${(v / 1e6).toFixed(4)}` } },
    ],
    series: [
      { name: '请求数', type: 'bar', data: top.map((r) => r.requests), barMaxWidth: 32, itemStyle: { color: '#409eff' } },
      { name: '成本', type: 'line', yAxisIndex: 1, data: top.map((r) => r.cost_micro), itemStyle: { color: '#e6a23c' } },
    ],
  }
})

function exportCSV() {
  const header = ['id', 'name', 'requests', 'errors', 'prompt_tokens', 'completion_tokens', 'cached_tokens', 'cost_usd', 'charged_usd', 'avg_latency_ms']
  const lines = [header.join(',')]
  for (const r of rows.value) {
    lines.push([
      r.id, `"${(r.name || '').replace(/"/g, '""')}"`, r.requests, r.errors, r.prompt_tokens, r.completion_tokens,
      r.cached_tokens, (r.cost_micro / 1e6).toFixed(6), (r.charged_micro / 1e6).toFixed(6), Math.round(r.avg_latency_ms || 0),
    ].join(','))
  }
  const blob = new Blob(['\ufeff' + lines.join('\n')], { type: 'text/csv;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `relaygo-stats-${dimension.value}-${Date.now()}.csv`
  a.click()
  URL.revokeObjectURL(a.href)
}

onMounted(async () => {
  const end = new Date()
  const start = new Date()
  start.setDate(start.getDate() - 6)
  const fmt = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  range.value = [fmt(start), fmt(end)]
  if (auth.isAdmin) {
    try {
      accounts.value = (await api.listAccounts({})).items || []
    } catch (e) {}
  }
  load()
})
</script>
