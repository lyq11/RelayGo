<template>
  <button class="link" :disabled="busy" @click="show">账单</button>
  <dialog ref="dialog" aria-label="消费账单">
    <template v-if="bill">
      <h2>消费账单</h2>
      <code>{{ bill.request_id }}</code>
      <p v-if="bill.estimated">上游未提供完整用量，本次按估算值结算。</p>
      <template v-if="bill.parts">
        <p>成交单价已含 {{ bill.rate_bp/10000 }} 倍分组定价，单位为美元 / 百万 Token。</p>
        <p v-if="bill.period">计费时段 {{ bill.period }}（北京时间，按请求开始时间）</p>
        <div class="overflow"><table><thead><tr><th>计费项</th><th>Token</th><th>成交单价</th><th>金额</th></tr></thead>
          <tbody><tr v-for="part in bill.parts" :key="part.label"><td>{{ part.label }}</td><td>{{ fmtInt(part.tokens) }}</td>
            <td>{{ fmtUSD(part.price) }}</td><td>{{ fmtUSD(part.amount) }}</td></tr></tbody>
        </table></div>
        <p v-if="difference > 0">余额不足，未收取 {{ fmtUSD(difference) }}</p>
      </template>
      <p v-else>本次没有计费单价快照，仅显示已记录的扣费。</p>
      <h3>实际扣费 {{ fmtUSD(bill.charged) }}</h3>
      <p v-if="bill.cost != null">管理员可见 · 上游成本 {{ fmtUSD(bill.cost) }} · 毛利 {{ fmtUSD(bill.profit) }}</p>
      <button class="close" @click="dialog?.close()">关闭</button>
    </template>
  </dialog>
</template>
<script setup lang="ts">
import { ref,computed } from 'vue'
import { api } from '../api/client'
import { fmtInt,fmtUSD } from '../utils/format'
const props=defineProps<{id:number}>()
const dialog=ref<HTMLDialogElement>(),bill=ref<any>(),busy=ref(false)
const difference=computed(()=>bill.value.parts.reduce((sum:number,p:any)=>sum+p.amount,0)-bill.value.charged)
async function show(){
  busy.value=true
  try { bill.value=await api.bill(props.id);dialog.value?.showModal() }
  catch { /* API already reports errors */ }
  finally { busy.value=false }
}
</script>
<style scoped>
.link{border:none;background:transparent;color:#087c77;cursor:pointer}
dialog{border:0;border-radius:16px;padding:26px;color:#16344a;text-align:left;white-space:normal;width:min(480px,78vw)}
dialog::backdrop{background:#102e4566}
.overflow{overflow:auto}table{width:100%;white-space:nowrap;text-align:right}
td,th{padding:10px 6px;border-bottom:1px solid #e5eff2}td:first-child,th:first-child{text-align:left}
h2{margin:0 0 8px}p,code{color:#587480;line-height:1.7;overflow-wrap:anywhere}
.close{background:#087c77;color:white;padding:10px 22px;border:none;border-radius:8px;cursor:pointer}
</style>
