// 组件测试公共挂载助手：补上 main.ts 里注册的全局能力（图标组件、v-loading 指令），
// 让页面测试与真实运行环境一致。
import { mount } from '@vue/test-utils'
import { ElLoading } from '../element'
import { registerIcons } from '../icons'

export function mountWithApp(component: any, options: any = {}) {
  const global = options.global || {}
  return mount(component, {
    ...options,
    global: {
      ...global,
      // v-loading 指令：真实环境由 ElLoading 注册；页面测试常把 ../element 整体 mock 掉，
      // 这里兜底给一个空指令，避免 "Failed to resolve directive: loading" 噪声。
      directives: { loading: {}, ...(global.directives || {}) },
      plugins: [...(global.plugins || []), ElLoading, { install: registerIcons }],
    },
  })
}
