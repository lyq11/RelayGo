<template>
  <div class="guide">
    <div class="bar">
      <label>模型
        <select v-if="models.length" aria-label="选择模型" v-model="choice">
          <option v-for="m in models" :key="m.model" :value="m">{{ m.model }}</option>
        </select>
        <span v-else>{{ busy ? '加载中…' : failed ? '模型读取失败' : '暂无可用模型' }}</span>
      </label>
      <button v-if="!busy && !selected" @click="$emit('retry')">重新加载</button>
      <button v-if="selected" @click="copy(selected.model)">复制模型名</button>
      <a href="#/usage?page=models">查看模型价格 →</a>
    </div>
    <div class="pages" role="group" aria-label="指南目录">
      <button v-for="name in pages" :key="name" :aria-pressed="page===name" @click="page=name">{{ name }}</button>
    </div>
    <div v-if="!apiBase(base)" class="notice">
      <label>请向管理员确认网关地址
        <input v-model.trim="manual" placeholder="https://你的网关/v1" aria-label="网关地址">
      </label>
      <p v-if="manual && !address">请输入完整的 HTTP(S) 地址，不含凭据、查询参数或具体接口路径。</p>
      <p v-else-if="!address">也可以在本机将 RELAYGO_BASE_URL 设为含 /v1 的地址，末尾不加斜杠。</p>
    </div>
    <p v-if="address.startsWith('http:')" class="notice">HTTP 会明文传输密钥。公网接入请使用 HTTPS。</p>
    <template v-if="page==='快速接入'">
      <h3><i>1</i>准备密钥和地址</h3>
      <p>在 <a href="#/usage?page=keys">我的 API Key</a> 创建密钥并立即保存，完整密钥只显示一次。登录密码不能用于接口调用。请勿将密钥写入网页、仓库或截图。</p>
      <div class="strip"><b>Base URL</b><code>{{ address || 'RELAYGO_BASE_URL' }}</code><button v-if="address" @click="copy(address)">复制地址</button></div>
      <div class="bar">
        <span>在当前终端运行，按提示粘贴密钥</span>
        <select v-model="terminal" aria-label="终端" @change="syncLanguage"><option>Bash</option><option>PowerShell 7.1+</option></select>
      </div>
      <div class="strip"><code>{{ setup }}</code><button @click="copy(setup)">复制命令</button></div>
      <h3><i>2</i>验证连接</h3>
      <p>先查询当前 Key 可用的模型。返回的 <code>data[].id</code> 中应包含所选模型名。查询余额时，<code>balance_infos[0].total_balance</code> 表示美元余额。</p>
      <div class="strip" v-for="check in checks" :key="check.name">
        <code>{{ check.command }}</code><button @click="copy(check.command)">复制{{ check.name }}查询</button>
      </div>
      <h3><i>3</i>发送第一条请求</h3>
      <template v-if="selected">
        <div class="bar">
          <select v-model="protocol" aria-label="接入协议"><option v-for="p in selected.protocols" :key="p">{{ p }}</option></select>
          <code>POST /v1/{{ pathFor(protocol) }}</code>
          <label v-if="selected.stream && lang==='cURL'"><input type="checkbox" v-model="stream">流式返回</label>
        </div>
        <div class="panel">
          <div class="bar">
            <button v-for="l in languages" :key="l" :aria-pressed="lang===l" @click="chooseLanguage(l)">{{ l }}</button>
            <button class="copy" @click="copy(sample)">复制示例</button>
          </div>
          <pre>{{ sample }}</pre>
        </div>
        <p v-if="lang==='Python'">使用 Python 3.10+，先运行 <code>python -m pip install -U {{ protocol==='Messages'?'anthropic':'openai' }}</code>，再将示例保存为 demo.py，运行 <code>python demo.py</code>。</p>
        <p v-if="lang==='Node.js'">使用 Node.js 20+，将示例保存为 demo.mjs，在同一终端运行 <code>node demo.mjs</code>。</p>
        <p v-if="streaming">流式响应通过 SSE 逐段返回，请读取 {{ protocol==='Responses'?'response.output_text.delta':protocol==='Messages'?'content_block_delta 中的 delta.text':'choices[0].delta.content' }}。</p>
        <p v-else>成功后在响应中查看 <code>{{ protocol==='Responses'?'output[].content[].text':protocol==='Messages'?'content[].text':'choices[0].message.content' }}</code>。</p>
        <p>执行示例会实际调用模型，可能产生费用。可在 <a href="#/usage?page=requests">请求明细</a> 核对状态、Token 和费用。</p>
      </template>
      <p v-else>有可用模型后，这里会自动生成对应的请求示例。</p>
    </template>
    <template v-else-if="page==='客户端配置'">
      <p>使用 CC Switch？前往 <a href="#/usage?page=keys">我的 API Key</a>，在密钥旁点击「导入 CC Switch」。</p>
      <h3>OpenAI 兼容客户端</h3>
      <p>选择自定义 OpenAI 兼容服务，API Key 填飞鱼密钥，模型 ID 填上方模型名。按客户端字段选择下面一种地址。</p>
      <div class="bar" v-if="selected"><label>接入协议 <select v-model="protocol" aria-label="接入协议"><option v-for="p in selected.protocols" :key="p">{{ p }}</option></select></label></div>
      <div v-for="row in addresses" :key="row.name" class="strip"><b>{{ row.name }}</b><code>{{ row.value }}</code><button v-if="address" @click="copy(row.value)">复制</button></div>
      <p>客户端自动追加 /v1 时填网关根地址。Messages 使用 Anthropic 兼容服务。请先在「快速接入」中设置终端密钥。</p>
      <template v-for="client in clients" :key="client.title">
        <h3>{{ client.title }} · {{ client.protocol }}</h3>
        <p v-if="!selected?.protocols.includes(client.protocol) || !selected.stream">请在上方选择支持 {{ client.protocol }} 和流式输出的模型。</p>
        <p v-else-if="!address">请先填写网关地址。</p>
        <template v-else>
          <p>{{ client.help }} <a :href="client.doc" target="_blank" rel="noopener noreferrer">官方配置说明 ↗</a></p>
          <div class="panel"><div class="bar"><span>{{ client.format }}</span><button class="copy" @click="copy(client.code)">复制配置</button></div><pre>{{ client.code }}</pre></div>
        </template>
      </template>
    </template>
    <template v-else>
      <h3>接口速查</h3>
      <p>以下路径从网关根地址算起。请求头使用 <code>Authorization: Bearer &lt;API Key&gt;</code>，POST 请求使用 <code>Content-Type: application/json</code>。</p>
      <div v-for="[path,info] in endpoints" :key="path" class="entry"><code>{{ path }}</code><span>{{ info }}</span></div>
      <p>同一轮多次请求可传相同的 <code>X-Session-Id</code>，并保持 Key 与模型一致。线路故障时可能切换，缓存命中取决于上游。</p>
      <h3>常见错误</h3>
      <div v-for="[status,info] in errors" :key="status" class="entry"><code>{{ status }}</code><span>{{ info }}</span></div>
      <p>仍有问题时，记录响应头 <code>X-Request-Id</code>、请求时间和模型名，在 <a href="#/usage?page=requests">请求明细</a> 查询或联系管理员。请勿发送完整密钥。</p>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { apiBase, example, languages, pathFor, ps, shell, type GuideModel, type Language } from '../utils/guide'
const props=defineProps<{models:GuideModel[];base:string;busy:boolean;failed:boolean}>()
const emit=defineEmits<{copy:[value:string];retry:[]}>()
const selected=defineModel<GuideModel>('selected')
const protocol=defineModel<string>('protocol',{required:true})
const choice=computed({get:()=>selected.value,set:(m:GuideModel)=>{selected.value=m;protocol.value=m.protocols[0]}})
const copy=(s:string)=>emit('copy',s)
const pages=['快速接入','客户端配置','接口与排错']
const page=ref(pages[0]), manual=ref(''), terminal=ref('Bash'), lang=ref<Language>('cURL'), stream=ref(false)
const address=computed(()=>apiBase(props.base||'') || apiBase(manual.value))
const root=computed(()=>address.value.slice(0,-3))
const streaming=computed(()=>!!selected.value?.stream && lang.value==='cURL' && stream.value)
const sample=computed(()=>example(address.value,selected.value?.model||'',protocol.value,lang.value,streaming.value))
function chooseLanguage(l:Language){
  lang.value=l
  if(l==='cURL' || l==='PowerShell') terminal.value=l==='cURL'?'Bash':'PowerShell 7.1+'
}
function syncLanguage(){
  if(lang.value==='cURL' || lang.value==='PowerShell') lang.value=terminal.value==='Bash'?'cURL':'PowerShell'
}
const setup=computed(()=>terminal.value==='Bash'
  ? 'read -rsp "API Key: " RELAYGO_API_KEY && export RELAYGO_API_KEY && echo'
  : '$env:RELAYGO_API_KEY = Read-Host "API Key" -MaskInput')
const checks=computed(()=>['models','balance'].map((path,i)=>({
  name:i?'余额':'模型',
  command:terminal.value==='Bash'
    ? 'curl -sS '+(address.value?shell(address.value+'/'+path):'"$RELAYGO_BASE_URL/'+path+'"')+' -H "Authorization: Bearer $RELAYGO_API_KEY"'
    : 'Invoke-RestMethod '+(address.value?ps(address.value+'/'+path):'"$env:RELAYGO_BASE_URL/'+path+'"')+' -Headers @{Authorization="Bearer $env:RELAYGO_API_KEY"}'
})))
const addresses=computed(()=>[
  {name:'Base URL',value:address.value||'网关根地址/v1'},
  {name:'完整请求地址',value:(address.value||'网关根地址/v1')+'/'+pathFor(protocol.value)},
  {name:'网关根地址',value:root.value||'不含 /v1'}
])
const clients=computed(()=>{
  const model=selected.value?.model||''
  return [
    {title:'Codex CLI',protocol:'Responses',format:'~/.codex/config.toml',
      doc:'https://developers.openai.com/codex/config-advanced/',
      help:'将前两行放在用户配置文件顶部，再合并服务商配置，已有同名项请修改原值。保存后在已设置密钥的终端运行 codex。',
      code:['model = '+JSON.stringify(model),'model_provider = "feiyu"','','[model_providers.feiyu]','name = "Feiyu"','base_url = '+JSON.stringify(address.value),'env_key = "RELAYGO_API_KEY"','wire_api = "responses"'].join('\n')},
    {title:'Claude Code',protocol:'Messages',format:'Bash',
      doc:'https://code.claude.com/docs/en/llm-gateway',
      help:'在 Bash 终端运行。Claude Code 会自动追加 /v1/messages，工具调用能力取决于模型。',
      code:'ANTHROPIC_BASE_URL='+shell(root.value)+' ANTHROPIC_AUTH_TOKEN="$RELAYGO_API_KEY" claude --model '+shell(model)}
  ]
})
const endpoints=[
  ['GET /v1/models','列出当前密钥可调用的模型，使用 data[].id。'],
  ['GET /v1/balance','查询账户余额和可用状态，不代表单个 Key 的预算。'],
  ['POST /v1/chat/completions','Chat 对话，传入 model 和 messages 数组。'],
  ['POST /v1/responses','Responses 请求，传入 model 和 input，用 max_output_tokens 控制输出。'],
  ['POST /v1/messages','Anthropic 消息，传入 model、messages 和 max_tokens。可用 x-api-key 鉴权，并附 anthropic-version: 2023-06-01。'],
  ['POST /v1/messages/count_tokens','估算 Messages 输入 Token，实际用量请查看结算记录。']
]
const errors=[
  ['400 · 参数错误','核对请求体字段和协议，检查 JSON 格式与输出上限。'],
  ['401 · 鉴权失败','检查当前终端的密钥变量。客户端的 API Key 输入框只填密钥本身。'],
  ['402 · 额度不足','检查可用余额和预算上限，余额不足时前往充值 / 兑换码。'],
  ['403 · 无权访问','检查密钥是否禁用、过期或限制了模型。'],
  ['404 · 未找到','检查地址是否多写了 /v1，再核对模型名和协议。'],
  ['429 · 请求受限','降低并发、请求频率或每分钟 Token 用量，稍后重试。'],
  ['502 · 上游异常','如返回 upstream_result_unknown，先核对请求明细，避免重复提交。'],
  ['503 · 暂不可用','当前没有可用线路，稍后再试或选择其他可用模型。']
]
</script>

<style scoped>
.guide{font-size:14px;color:#193c50;overflow-wrap:anywhere;line-height:1.65}
.bar,.strip,.pages,label{display:flex;align-items:center;gap:10px;flex-wrap:wrap;min-width:0}
.bar{margin:12px 0}
.bar a,.copy{margin-left:auto}
button,select,input{font:inherit;color:#076c69;background:white;border:1px solid #c7deda;border-radius:8px;padding:6px 10px;min-width:0;max-width:100%;box-sizing:border-box}
button{cursor:pointer;white-space:nowrap}
button:hover{border-color:#078575}
.pages{border-bottom:1px solid #d7e8e8;gap:4px}
.pages button{border:0;border-radius:0;background:transparent;padding:10px 12px;color:#567384}
.pages button[aria-pressed=true]{box-shadow:inset 0 -3px #078575;color:#006752;font-weight:700}
h3{font-size:17px;margin:24px 0 8px;display:flex;align-items:center;gap:10px}
i{font:600 14px/26px sans-serif;width:26px;text-align:center;border-radius:50%;color:#006752;background:#d9f5eb}
p{color:#506c7d;margin:8px 0 12px}
a{color:#00756b;text-underline-offset:3px}
.strip,.notice{background:#f3f9f9;border:1px solid #dcebea;padding:9px 14px;border-radius:10px;margin:8px 0}
.strip code{flex:1 1 180px}
code,pre{font:13px/1.7 Consolas,monospace;white-space:pre-wrap;overflow-wrap:anywhere}
.panel{background:#102d40;color:#dcfffb;border-radius:12px;padding:12px 16px}
.panel .bar{margin:0;border-bottom:1px solid #315265;padding-bottom:10px;gap:4px}
.panel button{color:#ceefeb;background:transparent;border-color:transparent}
.panel button[aria-pressed=true],.panel button:hover{color:#103a40;background:#a4f5df}
.panel .copy{border-color:#527281}
.entry{display:grid;grid-template-columns:minmax(250px,30%) 1fr;gap:10px;border-bottom:1px solid #e3eeee;padding:12px 0}
.entry code{color:#006752}
@media(max-width:640px){.entry{grid-template-columns:1fr;gap:4px}.pages button,.panel button{padding:7px 5px;font-size:13px}.strip,.panel{padding:10px}.bar a{margin-left:0}}
</style>
