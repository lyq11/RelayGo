<template>
  <div class="page">
    <div class="filters">
      <el-radio-group v-model="preset" @change="onPreset">
        <el-radio-button label="today">今天</el-radio-button>
        <el-radio-button label="7d">近 7 天</el-radio-button>
        <el-radio-button label="30d">近 30 天</el-radio-button>
      </el-radio-group>
      <el-date-picker v-model="range" type="daterange" value-format="YYYY-MM-DD" range-separator="~"
        start-placeholder="开始" end-placeholder="结束" @change="load" />
      <el-select v-if="auth.isAdmin" v-model="accountId" placeholder="全部账户" clearable style="width: 180px" @change="load">
        <el-option v-for="a in accounts" :key="a.id" :label="a.name" :value="a.id" />
      </el-select>
      <el-button :loading="loading" @click="load"><el-icon><Refresh /></el-icon></el-button>
    </div>

    <div class="cards">
      <StatCard label="请求数" :value="fmtInt(totals.requests)" :sub="`失败 ${fmtInt(totals.errors)} · 成功率 ${fmtPercent(totals.success_rate)}`" />
      <StatCard label="总 Token" :value="fmtInt(totals.total_tokens)"
        :sub="`输入 ${fmtInt(totals.prompt_tokens)} / 输出 ${fmtInt(totals.completion_tokens)}`" />
      <StatCard label="缓存命中 Token" :value="fmtInt(totals.cached_tokens)"
        :sub="`占输入 ${hitRate}`" color="#67c23a" />
      <StatCard label="上游成本" :value="fmtUSD(totals.cost_micro)" :sub="`对外扣费 ${fmtUSD(totals.charged_micro)}`" color="#e6a23c" />
      <StatCard label="平均延迟" :value="fmtMs(totals.avg_latency_ms)" :sub="`平均首字 ${fmtMs(totals.avg_ttft_ms)}`" />
      <StatCard label="思维链 Token" :value="fmtInt(totals.reasoning_tokens)" :sub="`缓存写入 ${fmtInt(totals.cache_write_tokens)}`" />
    </div>

    <div class="card" style="margin-top: 14px">
      <div class="chart-title">请求量 / Token 趋势</div>
      <EChart :option="trendOption" height="300px" />
    </div>

    <el-row :gutter="14" style="margin-top: 14px">
      <el-col :span="12">
        <div class="card">
          <div class="chart-title">成本 / 扣费趋势</div>
          <EChart :option="costOption" height="260px" />
        </div>
      </el-col>
      <el-col :span="12">
        <div class="card">
          <div class="chart-title">模型调用占比（请求数）</div>
          <EChart :option="pieOption" height="260px" />
        </div>
      </el-col>
    </el-row>

    <el-row :gutter="14" style="margin-top: 14px">
      <el-col :span="12">
        <div class="card">
          <div class="chart-title">Top 模型</div>
          <el-table :data="byBinding" size="small" :show-header="true" max-height="300">
            <el-table-column prop="name" label="对外模型" min-width="140" />
            <el-table-column label="请求数" width="90" align="right">
              <template #default="{ row }">{{ fmtInt(row.requests) }}</template>
            </el-table-column>
            <el-table-column label="Token" width="110" align="right">
              <template #default="{ row }">{{ fmtInt(row.prompt_tokens + row.completion_tokens) }}</template>
            </el-table-column>
            <el-table-column label="成本" width="110" align="right">
              <template #default="{ row }">{{ fmtUSD(row.cost_micro) }}</template>
            </el-table-column>
          </el-table>
        </div>
      </el-col>
      <el-col :span="12">
        <div class="card">
          <div class="chart-title">Top API Key</div>
          <el-table :data="byKey" size="small" max-height="300">
            <el-table-column prop="name" label="Key" min-width="140" />
            <el-table-column label="请求数" width="90" align="right">
              <template #default="{ row }">{{ fmtInt(row.requests) }}</template>
            </el-table-column>
            <el-table-column label="Token" width="110" align="right">
              <template #default="{ row }">{{ fmtInt(row.prompt_tokens + row.completion_tokens) }}</template>
            </el-table-column>
            <el-table-column label="扣费" width="110" align="right">
              <template #default="{ row }">{{ fmtUSD(row.charged_micro) }}</template>
            </el-table-column>
          </el-table>
        </div>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { fmtInt, fmtMs, fmtPercent, fmtUSD } from '../utils/format'
import StatCard from '../components/StatCard.vue'
import EChart from '../components/EChart.vue'

const auth = useAuthStore()
const loading = ref(false)
const preset = ref('7d')
const range = ref<[string, string] | null>(null)
const accountId = ref<number | null>(null)
const accounts = ref<any[]>([])

const totals = ref<any>({})
const points = ref<any[]>([])
const byBinding = ref<any[]>([])
const byKey = ref<any[]>([])

const hitRate = computed(() => {
  const p = Number(totals.value.prompt_tokens || 0)
  if (!p) return '0%'
  return `${((Number(totals.value.cached_tokens || 0) / p) * 100).toFixed(1)}%`
})

function params() {
  const p: any = {}
  if (range.value && range.value.length === 2) {
    p.from = range.value[0] + 'T00:00:00'
    p.to = range.value[1] + 'T23:59:59'
  }
  if (accountId.value) p.account_id = accountId.value
  return p
}

function onPreset() {
  const end = new Date()
  const start = new Date()
  if (preset.value === 'today') start.setHours(0, 0, 0, 0)
  else if (preset.value === '7d') start.setDate(start.getDate() - 6)
  else start.setDate(start.getDate() - 29)
  const fmt = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  range.value = [fmt(start), fmt(end)]
  load()
}

async function load() {
  loading.value = true
  try {
    const p = params()
    const interval = preset.value === 'today' ? 'hour' : 'day'
    const [ov, ts, bind, keys] = await Promise.all([
      api.statsOverview(p),
      api.statsTimeseries({ ...p, interval }),
      api.statsBreakdown({ ...p, dimension: 'binding' }),
      api.statsBreakdown({ ...p, dimension: 'key' }),
    ])
    totals.value = ov.totals || {}
    points.value = ts.points || []
    byBinding.value = (bind.rows || []).filter((r: any) => r.requests > 0)
    byKey.value = (keys.rows || []).filter((r: any) => r.requests > 0)
  } finally {
    loading.value = false
  }
}

const buckets = computed(() => points.value.map((p) => p.bucket))

const trendOption = computed(() => ({
  tooltip: { trigger: 'axis' },
  legend: { data: ['请求数', '输入 Token', '输出 Token', '缓存命中'] },
  grid: { left: 50, right: 30, top: 40, bottom: 40 },
  xAxis: { type: 'category', data: buckets.value },
  yAxis: [
    { type: 'value', name: '请求数' },
    { type: 'value', name: 'Token' },
  ],
  series: [
    { name: '请求数', type: 'bar', data: points.value.map((p) => p.requests), barMaxWidth: 26, itemStyle: { color: '#409eff' } },
    { name: '输入 Token', type: 'line', yAxisIndex: 1, smooth: true, data: points.value.map((p) => p.prompt_tokens), itemStyle: { color: '#67c23a' } },
    { name: '输出 Token', type: 'line', yAxisIndex: 1, smooth: true, data: points.value.map((p) => p.completion_tokens), itemStyle: { color: '#e6a23c' } },
    { name: '缓存命中', type: 'line', yAxisIndex: 1, smooth: true, data: points.value.map((p) => p.cached_tokens), itemStyle: { color: '#909399' } },
  ],
}))

const costOption = computed(() => ({
  tooltip: { trigger: 'axis' },
  legend: { data: ['上游成本', '对外扣费'] },
  grid: { left: 60, right: 30, top: 40, bottom: 40 },
  xAxis: { type: 'category', data: buckets.value },
  yAxis: { type: 'value', axisLabel: { formatter: (v: number) => `$${(v / 1e6).toFixed(4)}` } },
  series: [
    { name: '上游成本', type: 'line', smooth: true, areaStyle: { opacity: 0.15 }, data: points.value.map((p) => p.cost_micro), itemStyle: { color: '#e6a23c' } },
    { name: '对外扣费', type: 'line', smooth: true, areaStyle: { opacity: 0.15 }, data: points.value.map((p) => p.charged_micro), itemStyle: { color: '#409eff' } },
  ],
}))

const pieOption = computed(() => ({
  tooltip: { trigger: 'item' },
  legend: { type: 'scroll', bottom: 0 },
  series: [
    {
      type: 'pie',
      radius: ['42%', '68%'],
      center: ['50%', '44%'],
      data: byBinding.value.map((r) => ({ name: r.name || '(未知)', value: r.requests })),
      label: { formatter: '{b}: {c}' },
    },
  ],
}))

onMounted(async () => {
  if (auth.isAdmin) {
    try {
      const res = await api.listAccounts({})
      accounts.value = res.items || []
    } catch (e) {}
  }
  onPreset()
})
</script>

<style scoped>
.cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 12px; }
.chart-title { font-size: 14px; font-weight: 600; margin-bottom: 8px; }
</style>
