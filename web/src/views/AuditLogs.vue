<template>
  <div class="page">
    <div class="page-header"><div class="page-title">操作审计</div></div>
    <div class="card">
      <el-table :data="items" v-loading="loading" size="small">
        <el-table-column label="时间" width="160">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column prop="actor_name" label="操作人" width="120" />
        <el-table-column prop="action" label="动作" width="170" />
        <el-table-column prop="target" label="对象" width="120" />
        <el-table-column prop="target_id" label="对象 ID" width="90" />
        <el-table-column prop="detail" label="详情" min-width="200" show-overflow-tooltip />
        <el-table-column prop="ip" label="IP" width="160" show-overflow-tooltip />
      </el-table>
      <div style="display: flex; justify-content: flex-end; margin-top: 12px">
        <el-pagination v-model:current-page="page" :page-size="pageSize" :total="total"
          layout="total, prev, pager, next" @current-change="load" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from '../api/client'
import { fmtTime } from '../utils/format'

const items = ref<any[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = 50
const total = ref(0)

async function load() {
  loading.value = true
  try {
    const res: any = await api.listAuditLogs({ page: page.value, page_size: pageSize })
    items.value = res.items || []
    total.value = res.total || 0
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
