import { createApp } from 'vue'
import { createPinia } from 'pinia'
import './style.css'
import App from './App.vue'
import router from './router'
import { ElLoading, provideGlobalConfig, zhCn } from './element'
import { registerIcons } from './icons'

import { useAuthStore } from './stores/auth'

localStorage.removeItem('modles_token')
localStorage.removeItem('modles_user')
const app = createApp(App)
registerIcons(app)
app.use(ElLoading) // v-loading 指令
provideGlobalConfig({ locale: zhCn }, app, true) // 全局中文语言包（含命令式弹窗）
app.use(createPinia())
window.addEventListener('relaygo:expired', () => useAuthStore().logout())
app.use(router)
app.mount('#app')
