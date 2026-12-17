// 只注册控制台实际用到的图标，避免把整套 @element-plus/icons-vue 打进包里
import type { App } from 'vue'
import {
  ArrowDown,
  Connection,
  DataAnalysis,
  Document,
  Key,
  Odometer,
  Plus,
  Refresh,
  Share,
  Tickets,
  User,
  UserFilled,
  Wallet,
} from '@element-plus/icons-vue'

export function registerIcons(app: App) {
  const icons: Record<string, any> = {
    ArrowDown,
    Connection,
    DataAnalysis,
    Document,
    Key,
    Odometer,
    Plus,
    Refresh,
    Share,
    Tickets,
    User,
    UserFilled,
    Wallet,
  }
  for (const [name, comp] of Object.entries(icons)) {
    app.component(name, comp)
  }
}
