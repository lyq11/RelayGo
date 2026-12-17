// Element Plus 按需引入所需的"命令式"入口：
//   - ElMessage / ElMessageBox / v-loading 指令是函数式/指令式用法，需要显式引入并带上各自的样式
//   - 普通组件（el-table、el-dialog 等）由 unplugin-vue-components 按需自动解析
//   - provideGlobalConfig 用来设置全局语言包（zh-CN），保证组件与命令式弹窗的中文文案一致
//
// 注意：这里必须用 element-plus/es/components/xxx 的深路径导入，
// 直接从 'element-plus' 根入口导入会把整套组件打进包里（F10）。
import 'element-plus/theme-chalk/el-message.css'
import 'element-plus/theme-chalk/el-message-box.css'
import 'element-plus/theme-chalk/el-overlay.css'
import 'element-plus/theme-chalk/el-loading.css'

export { ElLoading } from 'element-plus/es/components/loading/index.mjs'
export { ElMessage } from 'element-plus/es/components/message/index.mjs'
export { ElMessageBox } from 'element-plus/es/components/message-box/index.mjs'
export { provideGlobalConfig } from 'element-plus/es/components/config-provider/index.mjs'
export { default as zhCn } from 'element-plus/es/locale/lang/zh-cn.mjs'
