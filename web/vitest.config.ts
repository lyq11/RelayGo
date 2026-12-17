import { defineConfig, mergeConfig } from 'vitest/config'
import viteConfig from './vite.config'

// 复用 vite 配置（包括 Element Plus 深路径按需解析插件），只覆盖测试相关的部分
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: 'jsdom',
      globals: true,
      include: ['src/**/*.test.ts'],
      setupFiles: ['./src/test/setup.ts'],
      css: false, // 组件样式在 jsdom 里没有意义，跳过 CSS 处理
      restoreMocks: true,
      clearMocks: true,
      // 组件测试比较慢，放宽超时避免 CI 抖动
      testTimeout: 20000,
      server: {
        deps: {
          // Element Plus 的 es 产物需要走 vite 转换
          inline: ['element-plus'],
        },
      },
    },
  }),
)
