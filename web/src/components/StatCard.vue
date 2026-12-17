<template>
  <div class="stat">
    <div class="label">{{ label }}</div>
    <div class="value" :style="{ color: color || '#303133' }">{{ value }}</div>
    <div v-if="sub" class="sub muted">{{ sub }}</div>
  </div>
</template>

<script setup lang="ts">
defineProps<{ label: string; value: string | number; sub?: string; color?: string }>()
</script>

<style scoped>
.stat {
  background: #fff; border-radius: 8px; padding: 14px 16px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, .04); min-height: 78px;
}
.label { font-size: 12px; color: #909399; margin-bottom: 6px; }
.value { font-size: 22px; font-weight: 600; line-height: 1.2; }
.sub { margin-top: 4px; }
</style>
