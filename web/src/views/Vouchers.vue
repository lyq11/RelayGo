<template>
  <div class="page vouchers">
    <div class="page-header"><div class="page-title">兑换码管理</div><el-button :loading="loading" @click="load(page)">刷新</el-button></div>
    <section class="card">
      <h3>批量生成</h3>
      <p>每张兑换码可为一个客户账户充值一次。完整码只在生成后显示，请妥善保存。</p>
      <form @submit.prevent="issue">
        <label>单张面额（美元）<input required type="number" min="0.000001" max="999999999.999999" step="0.000001" v-model="amount"></label>
        <label>数量（1–100）<input required type="number" min="1" max="100" v-model.number="count"></label>
        <label>有效天数（0 为永久）<input required type="number" min="0" max="3650" v-model.number="days"></label>
        <button :disabled="saving || !!codes">生成兑换码</button>
      </form>
      <div v-if="codes" class="result">
        <b>仅此一次，请先保存再关闭</b>
        <textarea readonly aria-label="本批兑换码" :value="codes" rows="5" @focus="($event.target as HTMLTextAreaElement).select()"></textarea>
        <el-button @click="copy">全部复制</el-button>
        <el-button @click="download">下载 TXT</el-button>
        <el-button @click="codes=''">已保存，清除明文</el-button>
      </div>
    </section>
    <section class="card">
      <h3>发行记录</h3>
      <p v-if="failed">读取失败，请刷新重试。</p>
      <el-table v-else :data="items" v-loading="loading" empty-text="还没有发行兑换码">
        <el-table-column label="编号 / 尾号" width="150"><template #default="{row}">#{{ row.ID }} · {{ row.Suffix }}</template></el-table-column>
        <el-table-column label="面额" min-width="108"><template #default="{row}">{{ fmtUSD(row.AmountMicro) }}</template></el-table-column>
        <el-table-column label="状态" width="94"><template #default="{row}"><el-tag :type="row.State==='未使用'?'success':row.State==='已兑换'?'primary':'info'">{{ row.State }}</el-tag></template></el-table-column>
        <el-table-column label="创建人 / 时间" min-width="175"><template #default="{row}">{{ row.Issuer }}<br>{{ fmtTime(row.CreatedAt) }}</template></el-table-column>
        <el-table-column label="到期时间" min-width="168"><template #default="{row}">{{ row.ExpiresAt?fmtTime(row.ExpiresAt):'永久有效' }}</template></el-table-column>
        <el-table-column label="到账账户 / 流水" min-width="178"><template #default="{row}"><span v-if="row.AccountID">账户 #{{ row.AccountID }} · 流水 #{{ row.LedgerID }}<br>{{ fmtTime(row.RedeemedAt) }}</span> <span v-else>—</span></template></el-table-column>
        <el-table-column label="操作" width="80" fixed="right"><template #default="{row}"><el-button v-if="row.State==='未使用'" link type="danger" :disabled="saving" @click="cancel(row)">作废</el-button></template></el-table-column>
      </el-table>
      <footer><el-button :disabled="loading||page===1" @click="load(page-1)">上一页</el-button> 第 {{ page }} 页 <el-button :disabled="loading||!more" @click="load(page+1)">下一页</el-button></footer>
    </section>
  </div>
</template>
<script setup lang="ts">
import { ref,onMounted } from 'vue'
import { ElMessage,ElMessageBox } from '../element'
import { fmtTime,fmtUSD,copyText } from '../utils/format'
import { api } from '../api/client'
const items=ref<any[]>([]),codes=ref(''),amount=ref(10),count=ref(1),days=ref(30)
const loading=ref(false),saving=ref(false),failed=ref(false),more=ref(false),page=ref(1)
let version=0
async function load(n:number){
  const id=++version
  loading.value=true
  failed.value=false
  try{
    const result=await api.vouchers(n)
    if(id!==version)return
    items.value=result.items
    more.value=result.more
    page.value=n
  }catch{if(id===version)failed.value=true}
  finally{if(id===version)loading.value=false}
}
async function issue(){
  if(saving.value||codes.value)return
  const value=Number(amount.value).toFixed(6),num=count.value,ttl=days.value
  saving.value=true
  try{
    await ElMessageBox.confirm('即将发行 '+num+' 张，每张 $'+value+'，合计 '+fmtUSD(Math.round(Number(value)*1e6)*num)+'。','确认生成')
    const result=await api.issueVouchers(value,num,ttl)
    codes.value=result.codes.join('\n')
    await load(1)
  }catch{ /* 用户取消或接口已提示 */ }
  finally{saving.value=false}
}
async function cancel(row:any){
  if(saving.value)return
  saving.value=true
  try{
    await ElMessageBox.confirm('作废 #'+row.ID+'（尾号 '+row.Suffix+'）后不可恢复。','确认作废',{type:'warning'})
    await api.voidVoucher(row.ID)
    ElMessage.success('已作废')
  }catch{ /* 用户取消或接口已提示 */ }
  finally{saving.value=false;await load(page.value)}
}
async function copy(){
  try{await copyText(codes.value);ElMessage.success('已复制')}catch{ElMessage.warning('请手动复制')}
}
function download(){
  const link=document.createElement('a')
  link.href=URL.createObjectURL(new Blob([codes.value],{type:'text/plain'}))
  link.download='vouchers-'+Date.now()+'.txt'
  link.click()
  setTimeout(()=>URL.revokeObjectURL(link.href),1000)
}
onMounted(()=>load(1))
</script>
<style scoped>
.card{margin-bottom:18px}h3{margin:0 0 14px}p{color:#64748b;line-height:1.7}
form{display:flex;flex-wrap:wrap;gap:16px;align-items:flex-end}
label{font-size:13px;color:#475569}input,textarea{display:block;margin-top:8px;border:1px solid #d4dce6;border-radius:7px;padding:10px;font-size:14px;width:100%;box-sizing:border-box}
form button{background:#1768a4;color:white;border:none;border-radius:7px;padding:11px 20px;cursor:pointer}
form button:disabled{opacity:.5;cursor:default}.result{margin-top:20px;padding:16px;background:#edf8f7;border-radius:10px}
textarea{margin-bottom:12px;font-family:monospace}footer{text-align:right;margin-top:16px}
</style>
