<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Right, Reading, CopyDocument, Close, Connection, DataAnalysis, Key, Expand, Check } from '@element-plus/icons-vue'
import { copyText } from '../utils/format'
import fish from '../assets/flying-fish.webp'

const props = defineProps<{canRegister:boolean;busy:boolean;error:string;openOnLoad?:boolean}>()
const emit = defineEmits<{clear:[];submit:[]}>()
const username=defineModel<string>('username',{required:true})
const password=defineModel<string>('password',{required:true})
const email=defineModel<string>('email',{required:true})
const registering=defineModel<boolean>('registering',{required:true})
const dialog=ref<HTMLDialogElement>()
const menu=ref(false)
const current=ref(0)
const sections=['首页','产品功能','接入指南','常见问题']
const features=[
  {icon:Connection,title:'多模型接入',body:'兼容 OpenAI 和 Anthropic 接口，更换模型只需修改模型名。'},
  {icon:DataAnalysis,title:'用量与账单',body:'逐笔查看输入、输出和缓存用量，核对每次调用的费用。'},
  {icon:Key,title:'独立 API Key',body:'为不同应用创建专用密钥，按密钥查看请求记录，随时停用。'},
]
const faq=[
  ['如何选择可用模型？','登录后打开「模型广场」，查看当前账户可用的模型、支持的协议和价格。示例中的 MODEL 需要替换为实际模型名。'],
  ['在哪里查看余额和充值？','在「账户概览」查看可用余额。打开「充值 / 兑换码」输入兑换码，同一账户下的密钥共享余额。'],
  ['如何核对一次请求的费用？','在「请求明细」按密钥、模型或时间查找请求，打开账单查看普通输入、缓存和输出费用。如果上游没有返回完整用量，账单会标注估算。']
]
function jump(i:number){
  menu.value=false
  current.value=i
  document.getElementById('section-'+i)?.scrollIntoView({behavior:matchMedia('(prefers-reduced-motion: reduce)').matches?'instant':'smooth'})
}
function open(signup=false){
  menu.value=false
  emit('clear')
  registering.value=signup && props.canRegister
  if (!dialog.value?.open) dialog.value?.showModal?.()
}
onMounted(()=>{if(props.openOnLoad)open()})
watch(()=>props.error, value=>{if(value && !dialog.value?.open)dialog.value?.showModal?.()})
const selected=ref(0)
const copied=ref('')
const examples=[
  {name:'Chat Completions',path:'chat/completions',body:{model:'MODEL',messages:[{role:'user',content:'你好'}]}},
  {name:'Responses',path:'responses',body:{model:'MODEL',input:'你好'}},
  {name:'Messages',path:'messages',body:{model:'MODEL',max_tokens:256,messages:[{role:'user',content:'你好'}]}}
]
const sample=computed(()=>{
  const ex=examples[selected.value]
  const headers=selected.value===2?['-H "x-api-key: $RELAYGO_API_KEY"', '-H "anthropic-version: 2023-06-01"']:['-H "Authorization: Bearer $RELAYGO_API_KEY"']
  return ['curl "$BASE_URL/'+ex.path+'"',...headers,'-H "Content-Type: application/json"',"-d '"+JSON.stringify(ex.body)+"'"].join(' '+String.fromCharCode(92)+'\n  ')
})
async function copy(){
  try{await copyText(sample.value);copied.value='已复制'}catch{copied.value='请手动复制'}
  setTimeout(()=>copied.value='',2000)
}
</script>

<template>
  <div class="landing" id="section-0">
    <header>
      <div class="wrap bar">
        <button class="brand" @click="jump(0)">
          <svg viewBox="0 0 50 44" fill="currentColor" aria-hidden="true">
            <path d="M2 20Q17 8 47 5Q39 21 24 25L6 36L12 24Z"/>
            <path d="M13 30Q34 25 42 18Q33 36 13 30" fill="#31b7ed"/>
            <path d="M15 17L37 10L18 21Z" fill="white"/>
          </svg>飞鱼 API
        </button>
        <nav :class="{expanded:menu}">
          <button v-for="(link,i) in sections" :key="link" :class="{active:i===current}" @click="jump(i)">{{ link }}</button>
        </nav>
        <div class="actions">
          <button class="login" @click="open()">登录</button>
          <button v-if="canRegister" class="blue signup" @click="open(true)">注册</button>
          <button class="mobile" aria-label="导航菜单" :aria-expanded="menu" @click="menu=!menu"><component :is="menu?Close:Expand"/></button>
        </div>
      </div>
    </header>
    <main>
      <section class="hero">
        <img class="fish" :src="fish" alt="飞鱼跃出蓝色海浪，身后是一轮橙红的太阳" fetchpriority="high">
        <div class="wrap">
          <div class="intro">
            <div class="overline"><i></i>多模型 API 服务</div>
            <h1>一个 API，<br>连接<span>多种大模型</span></h1>
            <p>兼容 OpenAI 与 Anthropic 接口，一把密钥调用多种模型。<br class="wide">实时查看用量，每笔费用都有明细。</p>
            <div class="buttons">
              <button class="blue" @click="open()">开始使用 <Right/></button>
              <button class="outline" @click="jump(2)"><Reading/>接入指南</button>
            </div>
          </div>
        </div>
      </section>
      <section class="wrap benefits" id="section-1" aria-label="产品功能">
        <article v-for="feature in features" :key="feature.title">
          <div class="icon"><component :is="feature.icon"/></div>
          <div><h2>{{feature.title}}</h2><p>{{feature.body}}</p></div>
        </article>
      </section>
      <section class="guide" id="section-2">
        <div class="wrap split">
          <div>
            <div class="overline"><i></i>接入指南</div>
            <h2>发出第一条请求</h2>
            <ol>
              <li>登录后在「我的 API Key」创建密钥。</li>
              <li>从「接入指南」复制 Base URL，设置环境变量 <code>BASE_URL</code> 和 <code>RELAYGO_API_KEY</code>。</li>
              <li>将示例中的 <code>MODEL</code> 替换为模型广场里的模型名，在终端运行命令。</li>
            </ol>
          </div>
          <div class="snippet">
            <div class="choices">
              <button v-for="(ex,i) in examples" :key="ex.path" :aria-pressed="selected===i" @click="selected=i;copied=''">{{ex.name}}</button>
            </div>
            <pre><code>{{sample}}</code></pre>
            <button class="copy" @click="copy"><component :is="copied==='已复制'?Check:CopyDocument"/>{{copied||'复制示例'}}</button>
          </div>
        </div>
      </section>
      <section class="wrap faq" id="section-3">
        <h2>常见问题</h2>
        <details v-for="[q,a] in faq" :key="q"><summary>{{q}}</summary><p>{{a}}</p></details>
      </section>
    </main>
    <footer>飞鱼 API &nbsp; · &nbsp; Powered by RelayGo</footer>
    <dialog ref="dialog" aria-labelledby="login-title" @close="emit('clear')" @click.self="dialog?.close()">
      <form @submit.prevent="emit('submit')">
        <button class="close" type="button" aria-label="关闭" @click="dialog?.close()"><Close/></button>
        <h2 id="login-title">{{registering?'注册飞鱼 API':'登录飞鱼 API'}}</h2>
        <label>用户名<input autofocus autocomplete="username" v-model.trim="username" required placeholder="请输入用户名"></label>
        <label v-if="registering">邮箱<input autocomplete="email" type="email" maxlength="254" v-model.trim="email" required placeholder="name@example.com"></label>
        <label>密码<input :autocomplete="registering?'new-password':'current-password'" type="password" v-model="password" required :placeholder="registering?'8–72 字节':'请输入密码'"></label>
        <p v-if="error" role="alert">{{error}}</p>
        <button type="submit" class="blue submit" :disabled="busy">{{busy?'提交中…':registering?'注册并登录':'登录'}}</button>
        <button type="button" class="switch" v-if="canRegister" :disabled="busy" @click="open(!registering)">{{registering?'已有账号？返回登录':'还没有账号？注册'}}</button>
      </form>
    </dialog>
  </div>
</template>

<style scoped>
.landing{--ink:#0c2447;--blue:#115bea;background:white;color:var(--ink);font:16px/1.65 "Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;min-height:100vh}
.landing *{box-sizing:border-box}
.wrap{width:min(86%,1220px);margin:auto}
button{font:inherit;line-height:1.2;border:0;background:none;color:inherit;padding:0;cursor:pointer;display:inline-flex;align-items:center;justify-content:center;gap:10px;transition:color .15s,background .15s}
button:hover,button.active{color:var(--blue)}
button:disabled{opacity:.6;cursor:wait}
svg{width:1.2em;height:1.2em}
button.blue{color:white;background:var(--blue);border-radius:10px;font-weight:600}
button.blue:hover{background:#0746bf}
header{background:#fff;position:relative;z-index:2;border-bottom:1px solid #dce9fa}
.bar,nav,.actions,.buttons{display:flex;align-items:center}
.bar{height:78px;justify-content:space-between}
.brand{font-weight:800;font-size:24px;gap:7px;letter-spacing:-.6px}
.brand svg{color:var(--blue);width:45px;height:43px}
nav{gap:clamp(28px,3.7vw,62px);height:100%}
nav button{height:100%;font-weight:500;color:#364966;position:relative}
nav button.active:after{content:"";height:3px;position:absolute;bottom:0;width:24px;border-radius:4px;background:var(--blue)}
.actions{gap:26px;font-weight:600}
.signup{height:40px;padding:0 26px}
.mobile{display:none}
.hero{position:relative;isolation:isolate;overflow:hidden;background:linear-gradient(100deg,#f5faff 0%,#ebf6ff 35%,#e2f1fc 65%);border-bottom:1px solid #e0edfc}
.fish{position:absolute;right:0;bottom:0;width:min(60vw,1000px);z-index:-1;mask-image:linear-gradient(90deg,transparent,#000 20%),linear-gradient(transparent,#000 3%);mask-composite:intersect;pointer-events:none}
.hero .wrap{min-height:clamp(536px,43vw,716px);display:flex;align-items:center}
.intro{padding:56px 0 64px}
.overline{display:flex;align-items:center;gap:12px;font-size:15px;letter-spacing:2px;color:#185ed8;font-weight:650}
.overline i{width:5px;height:15px;transform:skew(-22deg);background:#ff683a;box-shadow:8px 0 #ff9862;margin:0 10px 0 3px}
h1,h2,p{margin:0}
h1{font-size:clamp(52px,5.05vw,82px);font-weight:800;letter-spacing:-.045em;line-height:1.19;margin:20px 0 24px}
h1 span{color:var(--blue)}
p,li{color:#516782}
.intro p{font-size:clamp(16px,1.22vw,20px);line-height:1.95}
.buttons{gap:16px;margin-top:34px}
.buttons button{height:52px;padding:0 27px;min-width:148px;font-weight:600;border-radius:10px}
.buttons .blue{box-shadow:0 6px 15px #1260ef26}
.outline{background:#ffffffc9;border:1px solid #c4d6ef}
.outline:hover{border-color:var(--blue)}
.benefits{display:grid;grid-template-columns:repeat(3,1fr);padding:58px 0 64px}
article{display:flex;gap:19px;padding:0 clamp(16px,2.6vw,42px)}
article:first-child{padding-left:0}
article:last-child{padding-right:0}
article+article{border-left:1px solid #dae5f1}
.icon{flex:none;display:grid;place-items:center;width:54px;height:54px;border-radius:16px;color:var(--blue);background:#ecf4ff;font-size:25px}
article:nth-child(2) .icon{color:#0b8c9c;background:#e5f8f7}
article:nth-child(3) .icon{color:#e96d29;background:#fff1e6}
h2{font-size:32px;letter-spacing:-.02em;line-height:1.4}
article h2{font-size:20px;margin-bottom:9px}
article p{font-size:15px;line-height:1.85}
.guide{background:#f4f8ff;padding:80px 0}
.split{display:grid;grid-template-columns:2fr 3fr;gap:7%;align-items:center}
.guide h2{margin:14px 0 22px}
ol{padding-left:20px;margin:0}li{margin:10px 0}
li code{font-size:14px;color:#164583;overflow-wrap:anywhere}
.snippet{border-radius:18px;background:#0e274a;color:white;min-width:0;overflow:hidden;padding:0 24px 22px}
.choices{display:flex;gap:24px;border-bottom:1px solid #ffffff28;overflow:auto}
.choices button,.copy{font-size:14px;color:#aec5e8;white-space:nowrap;padding:20px 0 17px}
.choices button[aria-pressed=true]{color:white;border-bottom:2px solid #6cb9ff}
pre{font:14px/1.95 Consolas,monospace;white-space:pre-wrap;overflow-wrap:anywhere;color:#d1eeff;margin:24px 0}
.copy{padding:7px 12px;border:1px solid #ffffff40;border-radius:7px}
.copy:hover,.choices button:hover{color:white}
.faq{max-width:860px;padding:76px 0}
.faq h2{text-align:center;margin-bottom:32px}
details{border-bottom:1px solid #dae5f1;padding:19px 0}
summary{cursor:pointer;font-weight:600;list-style:none}
summary:after{content:"+";float:right;color:var(--blue);font-size:20px}
details[open] summary:after{content:"−"}
details p{margin-top:12px}
footer{font-size:14px;color:#58708e;text-align:center;padding:26px;border-top:1px solid #e4eaf2}
dialog{border:0;padding:0;color:var(--ink);border-radius:20px;width:min(420px,92vw);box-shadow:0 30px 100px #0d24484d}
dialog::backdrop{background:#0a203a66;backdrop-filter:blur(4px)}
form{padding:36px;position:relative}
form h2{font-size:25px;margin-bottom:24px}
.close{position:absolute;top:18px;right:18px;padding:5px}
label{display:block;margin-top:16px;font-size:15px;font-weight:600}
input{width:100%;font:inherit;font-weight:400;padding:11px 14px;border-radius:9px;border:1px solid #cbd9eb;margin-top:6px}
input:focus{outline:2px solid var(--blue)}
.submit,.switch{width:100%;margin-top:20px}
.submit{height:46px}
.switch{font-size:14px;color:var(--blue)}
[role=alert]{color:#b42318;margin-top:12px}
@media(max-width:1100px){
 .wrap{width:90%}.intro p{max-width:43vw}.wide{display:none}
 article{gap:12px}.icon{width:44px;height:44px;font-size:22px}
}
@media(max-width:820px){
 .bar{height:66px}.brand{font-size:21px}.brand svg{width:38px}.mobile{display:flex}
 nav{display:none}nav.expanded{display:grid;position:absolute;right:5%;top:60px;height:auto;background:white;padding:12px;gap:0;box-shadow:0 12px 42px #113a7226;border-radius:12px}
 nav button{padding:14px 30px}nav button.active:after{display:none}.actions{gap:18px;font-size:15px}.signup{height:36px;padding:0 18px}
 .intro{width:100%;padding:46px 0 calc(61vw + 16px);text-align:center}
 .hero .wrap{min-height:0}.hero{background:linear-gradient(#f7fbff,#e2f1fc 60%)}
 .fish{width:91%;mask-image:linear-gradient(90deg,transparent,black 12%),linear-gradient(transparent,black 7%);mask-composite:intersect}
 .overline,.buttons{justify-content:center}
 h1{font-size:clamp(37px,10vw,56px);margin:16px 0;line-height:1.24}
 .intro p{margin:auto;max-width:450px;font-size:15px;line-height:1.8;text-wrap:balance}
 .buttons{margin-top:22px;gap:12px}.buttons button{min-width:0;padding:0 19px;height:46px;font-size:15px}
 .benefits,.split{grid-template-columns:1fr;gap:28px}.benefits{padding:38px 0}
 article,article:first-child,article:last-child{padding:0 6px;gap:18px}article+article{border:0}
 article h2{font-size:18px;margin:0 0 4px}
 .guide,.faq{padding:46px 0}.guide h2{text-align:center}h2{font-size:26px}
 .snippet{padding:0 14px 14px}.choices{gap:14px}.choices button,pre{font-size:12px}
 form{padding:28px 24px}
}
</style>
