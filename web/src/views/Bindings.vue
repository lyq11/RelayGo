<template>
  <div class="page">
    <div class="page-header">
      <div class="page-title">绑定层（对外模型分发）</div>
      <div style="display:flex;gap:10px;flex-wrap:wrap">
        <AnnouncementEditor />
        <ReferencePrices :bindings="items" />
        <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>新建绑定</el-button>
      </div>
    </div>

    <el-alert type="info" :closable="false" style="margin-bottom: 12px">
      这里决定 <b>下游请求的 model 名</b> 走哪个上游站点的哪个上游模型。一个对外模型可绑定多个上游目标：
      <code>priority</code> 按优先级从小到大选择，同级按权重随机分配。<code>weighted</code> 在组内按权重随机分配。
      新会话优先选择健康主用线路。识别到会话 ID 后，网关在本进程内固定线路，空闲 60 分钟后失效。
      已绑定的线路连接失败才会尝试换线，收到 429 或 5xx 时保留原线路。停用或移除线路后重新分配。
      无会话 ID 的请求仍按次分配。
      每 30 秒检查模型列表，列表超时不会降级线路。优先展示近 2 分钟的真实请求结果。
      同一请求的故障切换受网关重试次数限制；结果未知的请求不自动重放。
    </el-alert>

    <div class="card">
      <el-table :data="items" v-loading="loading" size="small" row-key="id">
        <el-table-column type="expand">
          <template #default="{ row }">
            <div style="padding: 6px 16px 12px 48px">
              <section v-for="group in groups" :key="group.name" style="margin-bottom: 12px">
              <h4>{{ group.name }}</h4>
              <el-table :data="(row.targets || []).filter((t: any) => Boolean(t.backup) === group.backup)" size="small" border empty-text="暂无目标">
                <el-table-column label="站点" width="150">
                  <template #default="{ row: t }">
                    {{ t.site_name }}
                    <el-tag v-if="!t.site_enabled" size="small" type="danger">站点停用</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="连通状态" min-width="185">
                  <template #default="{ row: t }">
                    <el-tag size="small" :type="healthBadge(t).type" :title="healthBadge(t).detail">{{ healthBadge(t).label }}</el-tag>
                    <div v-if="t.enabled && t.site_enabled && t.model_enabled && health[t.site_model_id]" class="muted">
                      {{ observationText(health[t.site_model_id]) }}
                      <div v-if="health[t.site_model_id].probe" :title="health[t.site_model_id].probe?.detail">
                        {{ observationText(health[t.site_model_id].probe) }}
                      </div>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column prop="upstream_name" label="上游模型名" min-width="200">
                  <template #default="{ row: t }">
                    <span class="mono">{{ t.upstream_name }}</span>
                    <el-tag v-if="!t.model_enabled" size="small" type="danger" style="margin-left: 6px">模型停用</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="成本 输入/输出（$/Mtok）" width="230">
                  <template #default="{ row: t }">
                    {{ fmtUSD(t.price_in_micro, 4) }} / {{ fmtUSD(t.price_out_micro, 4) }}
                  </template>
                </el-table-column>
                <el-table-column label="优先级" width="140">
                  <template #default="{ row: t }">
                    <el-input-number v-model="t.priority" size="small" :min="0" style="width: 100px" @change="saveTarget(row, t)" />
                  </template>
                </el-table-column>
                <el-table-column label="权重" width="140">
                  <template #default="{ row: t }">
                    <el-input-number v-model="t.weight" size="small" :min="1" style="width: 100px" @change="saveTarget(row, t)" />
                  </template>
                </el-table-column>
                <el-table-column label="启用" width="80">
                  <template #default="{ row: t }">
                    <el-switch :model-value="t.enabled" @change="(v: boolean) => toggleTarget(row, t, v)" />
                  </template>
                </el-table-column>
                <el-table-column label="操作" width="155">
                  <template #default="{ row: t }">
                    <el-button link size="small" @click="moveTarget(row, t)">{{ t.backup ? '移到主用' : '移到备用' }}</el-button>
                    <el-button link type="danger" size="small" @click="removeTarget(row, t)">移除</el-button>
                  </template>
                </el-table-column>
              </el-table>
              <div style="margin-top: 10px">
                <el-button size="small" type="primary" plain @click="openAddTarget(row, group.backup)">
                  <el-icon><Plus /></el-icon>添加{{ group.name }}目标
                </el-button>
              </div>
              </section>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="主备监测" min-width="230">
          <template #default="{ row }">
            <div v-for="group in groups" :key="group.name">
              {{ group.name }}：{{ groupSummary(row, group.backup) }}
            </div>
          </template>
        </el-table-column>
        <el-table-column label="对外模型名" min-width="170">
          <template #default="{ row }"><ModelLogo :name="row.public_name" :category="row.category" :logo="row.logo" :size="21"/> <span class="mono" style="font-weight: 600">{{ row.public_name }}</span></template>
        </el-table-column>
        <el-table-column label="广场分类" min-width="110" show-overflow-tooltip>
          <template #default="{row}">{{ modelCategory(row.public_name,row.category) }}</template>
        </el-table-column>
        <el-table-column prop="description" label="说明" min-width="140" show-overflow-tooltip />
        <el-table-column label="策略" width="110">
          <template #default="{ row }">
            <el-tag size="small" :type="row.strategy === 'weighted' ? 'warning' : 'primary'">
              {{ row.strategy === 'weighted' ? '按权重' : '按优先级' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="售价覆盖" width="170">
          <template #default="{ row }">
            <span v-if="row.price_in_micro === null && row.price_out_micro === null" class="muted">沿用成本价</span>
            <span v-else>{{ row.price_in_micro !== null ? fmtUSD(row.price_in_micro, 4) : '成本' }} / {{ row.price_out_micro !== null ? fmtUSD(row.price_out_micro, 4) : '成本' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="RPM / TPM" width="130">
          <template #default="{ row }">{{ row.rpm_limit || '不限' }} / {{ row.tpm_limit || '不限' }}</template>
        </el-table-column>
        <el-table-column label="输出预授权上限" width="130" align="right">
          <template #default="{ row }">{{ fmtInt(row.max_output_tokens_cap) }}</template>
        </el-table-column>
        <el-table-column label="目标数" width="80" align="right">
          <template #default="{ row }">{{ (row.targets || []).length }}</template>
        </el-table-column>
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled" @change="(v: boolean) => toggle(row, v)" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="200" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="primary" size="small" @click="periodEditor?.open(row)">分时定价</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 绑定新增/编辑 -->
    <el-dialog v-model="dialog" :title="form.id ? '编辑绑定' : '新建绑定'" width="640px">
      <el-form label-width="160px">
        <el-form-item label="对外模型名" required>
          <el-input v-model="form.public_name" placeholder="下游请求里的 model 字段，如 gpt-4o / my-fast-model" />
        </el-form-item>
        <el-form-item label="模型广场分类">
          <el-select v-model="form.category" filterable allow-create default-first-option clearable
            :placeholder="'自动识别 · '+modelCategory(form.public_name)" style="width:100%">
            <el-option v-for="name in categories" :key="name" :label="name" :value="name" />
          </el-select>
          <small class="muted">选择已有分类，或输入自定义分类后按回车。清空后按对外模型名自动识别。</small>
        </el-form-item>
        <el-form-item label="模型 Logo">
          <div style="display:flex;align-items:center;gap:10px">
            <ModelLogo :name="form.public_name" :category="form.category" :logo="form.logo" :size="36"/>
            <input ref="logoFile" hidden type="file" accept="image/png,image/jpeg,image/webp" @change="uploadLogo">
            <el-button :loading="readingLogo" @click="logoFile?.click()">上传 Logo</el-button>
            <el-button v-if="form.logo" link :disabled="readingLogo" @click="form.logo=''">恢复默认</el-button>
          </div>
          <small class="muted" style="width:100%">PNG、JPG 或 WebP，最大 2 MB。未上传时按模型系列显示。</small>
        </el-form-item>
        <el-form-item label="说明">
          <el-input v-model="form.description" />
        </el-form-item>
        <el-form-item label="路由策略">
          <el-radio-group v-model="form.strategy">
            <el-radio-button label="priority">按优先级</el-radio-button>
            <el-radio-button label="weighted">按权重</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="对外售价覆盖">
          <el-switch v-model="priceOverride" active-text="自定义对外售价（美元 / 百万 token）" />
        </el-form-item>
        <template v-if="priceOverride">
          <el-form-item label="输入价 $/Mtok">
            <el-input-number v-model="form.price_in_usd" :min="0" :step="0.1" :precision="4" />
            <el-input-number v-model="form.price_out_usd" :min="0" :step="0.1" :precision="4" style="margin-left: 10px" />
            <span class="muted" style="margin-left: 8px">输入 / 输出</span>
          </el-form-item>
          <el-form-item label="缓存读 / 写 $/Mtok">
            <el-input-number v-model="form.price_cache_read_usd" :min="0" :step="0.05" :precision="4" />
            <el-input-number v-model="form.price_cache_write_usd" :min="0" :step="0.05" :precision="4" style="margin-left: 10px" />
          </el-form-item>
        </template>
        <el-form-item label="RPM 限制">
          <el-input-number v-model="form.rpm_limit" :min="0" :step="10" />
          <span class="muted" style="margin-left: 8px">0 = 不限</span>
        </el-form-item>
        <el-form-item label="TPM 限制">
          <el-input-number v-model="form.tpm_limit" :min="0" :step="1000" />
          <span class="muted" style="margin-left: 8px">0 = 不限</span>
        </el-form-item>
        <el-form-item label="输出预授权上限">
          <el-input-number v-model="form.max_output_tokens_cap" :min="0" :step="256" />
          <span class="muted" style="margin-left: 8px">预算预授权时按此封顶；0 = 用全局默认</span>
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

    <!-- 添加目标 -->
    <PriceWindows ref="periodEditor" />
    <el-dialog v-model="targetDialog" :title="targetForm.backup ? '添加备用目标' : '添加主用目标'" width="520px">
      <el-form label-width="130px">
        <el-form-item label="上游模型" required>
          <el-select v-model="targetForm.site_model_id" filterable :loading="loadingTargets" no-data-text="暂无已启用的站点模型" placeholder="选择站点 / 模型" style="width: 100%">
            <el-option v-for="m in targetOptions" :key="m.id" :label="`${m.site_name} / ${m.upstream_name}${m.supports_responses ? ' · Responses' : ''}`" :value="m.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="优先级">
          <el-input-number v-model="targetForm.priority" :min="0" :step="1" />
          <span class="muted" style="margin-left: 8px">数字越小越优先</span>
        </el-form-item>
        <el-form-item label="权重">
          <el-input-number v-model="targetForm.weight" :min="1" :step="1" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="targetDialog = false">取消</el-button>
        <el-button type="primary" :disabled="loadingTargets || !targetForm.site_model_id" @click="saveNewTarget">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { modelCategory } from '../utils/modelCategory'
import ModelLogo from '../components/ModelLogo.vue'
import ReferencePrices from '../components/ReferencePrices.vue'
import AnnouncementEditor from '../components/AnnouncementEditor.vue'
import PriceWindows from '../components/PriceWindows.vue'
const periodEditor=ref<InstanceType<typeof PriceWindows>>()
import { ElMessage, ElMessageBox } from '../element'
import { api } from '../api/client'
import { fmtInt, fmtUSD, fromMicro, toMicro } from '../utils/format'

const items = ref<any[]>([])
const logoFile=ref<HTMLInputElement>()
const readingLogo=ref(false)
async function uploadLogo(event:Event){
  const input=event.target as HTMLInputElement
  const file=input.files?.[0]
  input.value=''
  if(!file)return
  if(!['image/png','image/jpeg','image/webp'].includes(file.type)||file.size>2*1024*1024){
    ElMessage.warning('请选择不超过 2 MB 的 PNG、JPG 或 WebP 图片')
    return
  }
  const draft=form.value
  readingLogo.value=true
  try{
    const image=await createImageBitmap(file)
    try{
      const canvas=document.createElement('canvas')
      canvas.width=canvas.height=96
      const scale=96/Math.max(image.width,image.height)
      const width=image.width*scale,height=image.height*scale
      const ctx=canvas.getContext('2d')
      if(!ctx)throw new Error()
      ctx.drawImage(image,(96-width)/2,(96-height)/2,width,height)
      draft.logo=canvas.toDataURL('image/png')
    }finally{ image.close() }
  }catch{ElMessage.error('无法读取 Logo，请换一张图片')}
  finally{readingLogo.value=false}
}
const categories = computed(()=>[...new Set(items.value.map(m=>modelCategory(m.public_name,m.category)))])
const siteModels = ref<any[]>([])
const groups = [{ name: '主用组', backup: false }, { name: '备用组', backup: true }]
type Observation = { state: string; detail: string; checked_at: string; latency_ms: number }
const health = ref<Record<number, Observation & { probe?: Observation }>>({})
function observationText(h?: Observation) {
  if (!h) return ''
  const time = new Date(h.checked_at).toLocaleTimeString()
  if (h.state === 'timeout') return `列表超时 · ${time}`
  const source = h.state === 'listed' ? '列表可见' : h.state === 'unknown' ? '列表未确认' : '实际请求'
  return `${source} · ${h.latency_ms} ms · ${time}`
}
let timer: ReturnType<typeof setInterval> | undefined
let checking = false

async function loadHealth() {
  if (checking) return
  checking = true
  try { health.value = (await api.modelHealth()).items || {} }
  catch { health.value = {} }
  finally { checking = false }
}

function healthBadge(t: any): { type: 'info' | 'success' | 'danger' | 'warning'; label: string; detail?: string } {
  if (!t.enabled || !t.site_enabled || !t.model_enabled) return { type: 'info', label: '已停用' }
  const h = health.value[t.site_model_id]
  if (!h) return { type: 'info', label: '暂无监测结果' }
  if (h.state === 'ok') return { type: 'success', label: '收到成功响应', detail: h.detail }
  if (h.state === 'timeout') return { type: 'warning', label: '推理未确认', detail: h.detail }
  if (h.state === 'listed') return { type: 'success', label: '模型可见', detail: h.detail }
  if (h.state === 'down') return { type: 'danger', label: '请求异常', detail: h.detail }
  return { type: 'warning', label: '无法确认', detail: h.detail }
}

function groupSummary(row: any, backup: boolean) {
  const targets = (row.targets || []).filter((t: any) => Boolean(t.backup) === backup && t.enabled && t.site_enabled && t.model_enabled && t.priority >= 0)
  if (!targets.length) return '无启用目标'
  const states = targets.map((t: any) => health.value[t.site_model_id]?.state)
  const available = states.filter((s: string) => s === 'ok' || s === 'listed').length
  const down = states.filter((s: string) => s === 'down').length
  return `有响应 ${available} · 异常 ${down} · 未确认 ${states.length - available - down}`
}
const loading = ref(false)
const saving = ref(false)
const dialog = ref(false)
const targetDialog = ref(false)
const priceOverride = ref(false)
const form = ref<any>({})
const targetForm = ref<any>({ binding: null, site_model_id: null, priority: 0, weight: 1 })

async function load() {
  loading.value = true
  try {
    items.value = (await api.listBindings()).items || []
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = {
    public_name: '', category: '', description: '', strategy: 'priority', rpm_limit: 0, tpm_limit: 0,
    max_output_tokens_cap: 1024, enabled: true, price_in_usd: 0, price_out_usd: 0, price_cache_read_usd: 0, price_cache_write_usd: 0,
  }
  priceOverride.value = false
  dialog.value = true
}

function openEdit(row: any) {
  form.value = {
    ...row,
    price_in_usd: row.price_in_micro !== null ? fromMicro(row.price_in_micro) : 0,
    price_out_usd: row.price_out_micro !== null ? fromMicro(row.price_out_micro) : 0,
    price_cache_read_usd: row.price_cache_read_micro !== null ? fromMicro(row.price_cache_read_micro) : 0,
    price_cache_write_usd: row.price_cache_write_micro !== null ? fromMicro(row.price_cache_write_micro) : 0,
  }
  priceOverride.value = row.price_in_micro !== null || row.price_out_micro !== null
  dialog.value = true
}

function confirmPrice(binding:any, models:any[]) {
  if (models.some(m => !(binding.price_in_micro ?? m.price_in_micro) || !(binding.price_out_micro ?? m.price_out_micro))) {
    return window.confirm('有线路未设置完整售价。除明确免费外，该线路不会对外提供服务。仍要保存吗？')
  }
  const below = models.some(m => {
    const input = binding.price_in_micro ?? m.price_in_micro
    const output = binding.price_out_micro ?? m.price_out_micro
    return input < m.price_in_micro || output < m.price_out_micro ||
      ['price_cache_read_micro','price_cache_write_micro'].some(k => ((binding[k] ?? m[k]) || input) < (m[k] || m.price_in_micro))
  })
  return !below || window.confirm('标准售价低于部分上游成本，可能产生亏损。确认保存吗？')
}

async function save() {
  if(readingLogo.value){ElMessage.warning('请等待 Logo 处理完成');return}
  if (!form.value.public_name) {
    ElMessage.warning('请填写对外模型名')
    return
  }
  saving.value = true
  try {
    const body: any = {
      public_name: form.value.public_name,
      category: form.value.category?.trim() || '',
      logo: form.value.logo || '',
      description: form.value.description || '',
      strategy: form.value.strategy,
      rpm_limit: form.value.rpm_limit || 0,
      tpm_limit: form.value.tpm_limit || 0,
      max_output_tokens_cap: form.value.max_output_tokens_cap || 0,
      enabled: form.value.enabled,
      price_in_micro: priceOverride.value ? toMicro(form.value.price_in_usd) : null,
      price_out_micro: priceOverride.value ? toMicro(form.value.price_out_usd) : null,
      price_cache_read_micro: priceOverride.value ? toMicro(form.value.price_cache_read_usd) : null,
      price_cache_write_micro: priceOverride.value ? toMicro(form.value.price_cache_write_usd) : null,
    }
    const linked = (form.value.targets || []).map((t:any) => siteModels.value.find(m=>m.id===t.site_model_id) || t)
    if (!confirmPrice(body,linked)) return
    if (form.value.id) await api.updateBinding(form.value.id, body)
    else await api.createBinding(body)
    ElMessage.success('已保存')
    dialog.value = false
    load()
  } finally {
    saving.value = false
  }
}

async function toggle(row: any, v: boolean) {
  await api.updateBinding(row.id, {
    public_name: row.public_name, description: row.description, strategy: row.strategy,
    price_in_micro: row.price_in_micro, price_out_micro: row.price_out_micro,
    price_cache_read_micro: row.price_cache_read_micro, price_cache_write_micro: row.price_cache_write_micro,
    rpm_limit: row.rpm_limit, tpm_limit: row.tpm_limit, max_output_tokens_cap: row.max_output_tokens_cap, enabled: v,
  })
  row.enabled = v
}

async function remove(row: any) {
  await ElMessageBox.confirm(`确定删除绑定「${row.public_name}」？下游使用该名称的请求会立即失败。`, '确认删除', { type: 'warning' })
  await api.deleteBinding(row.id)
  ElMessage.success('已删除')
  load()
}

const targetOptions = ref<any[]>([])
const loadingTargets = ref(false)
async function openAddTarget(row: any, backup: boolean) {
  targetForm.value = { binding: row, backup, site_model_id: null, priority: 0, weight: 1 }
  const draft = targetForm.value
  targetOptions.value = []
  loadingTargets.value = true
  targetDialog.value = true
  try {
    const [sites, models] = await Promise.all([api.listSites(), api.listSiteModels()])
    if (targetForm.value !== draft) return
    const enabledSites = new Set(sites.items.filter((s: any) => s.enabled).map((s: any) => s.id))
    siteModels.value = models.items || []
    targetOptions.value = siteModels.value.filter(m => m.enabled && enabledSites.has(m.site_id))
  } catch {
    if (targetForm.value === draft) {
      targetDialog.value = false
      ElMessage.error('加载上游模型失败，请重新打开添加窗口')
    }
  } finally {
    if (targetForm.value === draft) loadingTargets.value = false
  }
}

async function saveNewTarget() {
  const model = targetOptions.value.find(m => m.id === targetForm.value.site_model_id)
  if (!model) {
    ElMessage.warning('请选择上游模型')
    return
  }
  if (!confirmPrice(targetForm.value.binding,[model])) return
  await api.createTarget(targetForm.value.binding.id, {
    site_model_id: targetForm.value.site_model_id,
    backup: targetForm.value.backup,
    priority: targetForm.value.priority,
    weight: targetForm.value.weight,
  })
  ElMessage.success('已添加')
  targetDialog.value = false
  load()
}

async function moveTarget(binding: any, t: any) {
  const backup = !t.backup
  await api.updateTarget(binding.id, t.id, { priority: t.priority, weight: t.weight, enabled: t.enabled, backup })
  t.backup = backup
}

async function saveTarget(binding: any, t: any) {
  await api.updateTarget(binding.id, t.id, { priority: t.priority, weight: t.weight, enabled: t.enabled })
  ElMessage.success('已保存')
}

async function toggleTarget(binding: any, t: any, v: boolean) {
  await api.updateTarget(binding.id, t.id, { priority: t.priority, weight: t.weight, enabled: v })
  t.enabled = v
}

async function removeTarget(binding: any, t: any) {
  await ElMessageBox.confirm(`移除目标「${t.site_name} / ${t.upstream_name}」？`, '确认', { type: 'warning' })
  await api.deleteTarget(binding.id, t.id)
  ElMessage.success('已移除')
  load()
}

onMounted(async () => {
  void loadHealth()
  timer = setInterval(loadHealth, 10_000)
  try {
    siteModels.value = (await api.listSiteModels()).items || []
  } catch (e) {}
  load()
})
onUnmounted(() => clearInterval(timer))
</script>
