import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import Components from 'unplugin-vue-components/vite'
import { elementDeepResolver } from './build/element-resolver'

// 开发模式下把 /api 和 /v1 代理到本地网关；构建产物输出到 web/dist（Go 侧 embed 使用）
export default defineConfig({
  // Element Plus 按需引入（F10）：解析到 es/components/<dir> 深路径，避免整库进包
  plugins: [vue(), Components({ dts: false, resolvers: [elementDeepResolver()] })],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: process.env.MODLES_BACKEND || 'http://127.0.0.1:18082', changeOrigin: true },
      '/v1': { target: process.env.MODLES_BACKEND || 'http://127.0.0.1:18082', changeOrigin: true },
      '/healthz': { target: process.env.MODLES_BACKEND || 'http://127.0.0.1:18082', changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 600,
    rollupOptions: {
      output: {
        manualChunks(id: string) {
          if (id.includes('node_modules')) {
            if (id.includes('echarts') || id.includes('zrender')) return 'vendor-echarts'
            if (id.includes('element-plus') || id.includes('@element-plus') || id.includes('@popperjs') || id.includes('@floating-ui')) return 'vendor-element'
            if (id.includes('/vue/') || id.includes('vue-router') || id.includes('pinia') || id.includes('@vue/')) return 'vendor-vue'
            if (id.includes('axios')) return 'vendor-axios'
            return 'vendor'
          }
        },
      },
    },
  },
})
