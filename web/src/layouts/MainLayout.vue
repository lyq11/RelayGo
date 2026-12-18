<template>
  <el-container class="layout">
    <el-aside :width="collapsed ? '64px' : '210px'" class="aside">
      <div class="logo" title="RelayGo · 飞鱼网关" @click="router.push('/')">
        <img src="/feiyu.svg" width="32" height="32" :alt="collapsed ? '飞鱼网关' : ''">
        <span v-if="!collapsed">RelayGo · 飞鱼网关</span>
      </div>
      <el-menu
        :default-active="activeMenu"
        :collapse="collapsed"
        :collapse-transition="false"
        router
        background-color="#1f2d3d"
        text-color="#bfcbd9"
        active-text-color="#409eff"
      >
        <el-menu-item index="/dashboard"><el-icon><Odometer /></el-icon><template #title>概览</template></el-menu-item>
        <el-menu-item index="/usage"><el-icon><Wallet /></el-icon><template #title>客户中心</template></el-menu-item>
        <el-menu-item index="/logs"><el-icon><Document /></el-icon><template #title>请求日志</template></el-menu-item>
        <el-menu-item index="/stats"><el-icon><DataAnalysis /></el-icon><template #title>统计报表</template></el-menu-item>
        <el-menu-item index="/keys"><el-icon><Key /></el-icon><template #title>API Key</template></el-menu-item>
        <el-menu-item index="/budgets"><el-icon><Wallet /></el-icon><template #title>预算</template></el-menu-item>
        <template v-if="auth.isAdmin">
          <el-sub-menu index="upstream">
            <template #title><el-icon><Connection /></el-icon><span>上游接入</span></template>
            <el-menu-item index="/sites">站点</el-menu-item>
            <el-menu-item index="/local-upstream">本地上游</el-menu-item>
            <el-menu-item index="/site-models">上游模型</el-menu-item>
          </el-sub-menu>
          <el-menu-item index="/bindings"><el-icon><Share /></el-icon><template #title>绑定层</template></el-menu-item>
          <el-menu-item index="/commerce"><el-icon><Wallet /></el-icon><template #title>定价与利润</template></el-menu-item>
          <el-menu-item index="/vouchers"><el-icon><Tickets /></el-icon><template #title>兑换码管理</template></el-menu-item>
          <el-menu-item index="/accounts"><el-icon><UserFilled /></el-icon><template #title>账户</template></el-menu-item>
          <el-menu-item index="/users"><el-icon><User /></el-icon><template #title>控制台用户</template></el-menu-item>
          <el-menu-item index="/audit"><el-icon><Tickets /></el-icon><template #title>操作审计</template></el-menu-item>
        </template>
      </el-menu>
    </el-aside>

    <el-container>
      <el-header class="header">
        <div class="left">
          <el-icon class="collapse-btn" @click="collapsed = !collapsed">
            <Expand v-if="collapsed" />
            <Fold v-else />
          </el-icon>
          <span class="title">{{ route.meta.title || '' }}</span>
        </div>
        <div class="right">
          <el-tag v-if="auth.isAdmin" type="danger" effect="plain" size="small">管理员</el-tag>
          <el-tag v-else type="info" effect="plain" size="small">
            账户：{{ auth.user?.account_name || auth.user?.account_id }}
          </el-tag>
          <el-dropdown @command="onCommand">
            <span class="user">
              <el-icon><User /></el-icon>
              {{ auth.user?.username }}
              <el-icon><ArrowDown /></el-icon>
            </span>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="profile">个人设置</el-dropdown-item>
                <el-dropdown-item command="logout" divided>退出登录</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </el-header>
      <el-main class="main">
        <router-view />
      </el-main>
    </el-container>
  </el-container>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const collapsed = ref(false)
const activeMenu = computed(() => (route.path === '/' ? '/' : '/' + route.path.split('/')[1]))

function onCommand(cmd: string) {
  if (cmd === 'logout') {
    auth.logout()
    router.replace('/')
  } else if (cmd === 'profile') {
    router.push('/profile')
  }
}
</script>

<style scoped>
.layout { height: 100vh; }
.aside { background: #1f2d3d; transition: width .2s; overflow-x: hidden; }
.logo {
  display: flex; align-items: center; justify-content: center; gap: 8px;
  height: 56px; line-height: 56px; text-align: center; color: #fff;
  font-weight: 600; font-size: 15px; letter-spacing: 1px; cursor: pointer;
  background: #18232f; white-space: nowrap; overflow: hidden;
}
.aside :deep(.el-menu) { border-right: none; }
.header {
  height: 56px; display: flex; align-items: center; justify-content: space-between;
  background: #fff; border-bottom: 1px solid #eef0f3; padding: 0 20px;
}
.left { display: flex; align-items: center; gap: 14px; }
.collapse-btn { font-size: 18px; cursor: pointer; color: #606266; }
.title { font-size: 15px; font-weight: 600; }
.right { display: flex; align-items: center; gap: 12px; }
.user { display: flex; align-items: center; gap: 4px; cursor: pointer; font-size: 14px; }
.main { padding: 0; overflow-y: auto; background: #f5f7fa; }
</style>
