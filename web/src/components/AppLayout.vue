<template>
  <el-container class="layout">
    <el-aside v-if="!isMobile" :width="collapsed ? '64px' : '200px'" class="aside">
      <SideMenu :collapsed="collapsed" />
    </el-aside>
    <el-drawer v-else v-model="drawer" direction="ltr" size="220px" :with-header="false" class="menu-drawer">
      <SideMenu :collapsed="false" @navigate="drawer = false" />
    </el-drawer>

    <el-container class="main-col">
      <el-header class="header" height="52px">
        <el-button text circle @click="isMobile ? (drawer = true) : (collapsed = !collapsed)">
          <el-icon :size="18"><Fold v-if="!collapsed || isMobile" /><Expand v-else /></el-icon>
        </el-button>
        <span class="crumb">{{ route.meta.title }}</span>
        <div class="spacer" />
        <el-tooltip :content="store.kernel.running ? '内核运行中' : '内核没有响应，见页面顶部的说明'">
          <div class="kernel hide-mobile" :class="{ down: store.loaded && !store.kernel.running }">
            <span class="dot" />
            <span>{{ KERNEL_LABEL[store.kernel.active] }} {{ store.kernel.version }}</span>
          </div>
        </el-tooltip>
        <el-tooltip :content="store.theme === 'dark' ? '切换到浅色' : '切换到深色'">
          <el-button text circle @click="setTheme(store.theme === 'dark' ? 'light' : 'dark')">
            <el-icon :size="17"><Moon v-if="store.theme === 'light'" /><Sunny v-else /></el-icon>
          </el-button>
        </el-tooltip>
        <el-dropdown v-if="!store.desktop" trigger="click" @command="onCommand">
          <el-button text circle><el-icon :size="17"><User /></el-icon></el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="logout" :icon="SwitchButton">退出登录</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-header>

      <KernelAlert />
      <PendingBar v-if="route.meta.config" />

      <el-main class="main">
        <router-view v-slot="{ Component }">
          <keep-alive :include="['Connections', 'Logs']">
            <component :is="Component" />
          </keep-alive>
        </router-view>
      </el-main>
    </el-container>
    <ApplyDialog />
  </el-container>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Expand, Fold, Moon, Sunny, SwitchButton, User } from '@element-plus/icons-vue'
import SideMenu from './SideMenu.vue'
import PendingBar from './PendingBar.vue'
import KernelAlert from './KernelAlert.vue'
import ApplyDialog from './ApplyDialog.vue'
import { refresh, refreshKernel, refreshState, setTheme, store } from '../stores/config'
import { KERNEL_LABEL } from '../mock/render'
import { logout } from '../api/server'
import { startLive, stopLive } from '../api/kernel'

const route = useRoute()
const router = useRouter()
const collapsed = ref(false)
const drawer = ref(false)
const width = ref(window.innerWidth)
const isMobile = computed(() => width.value < 768)

const onResize = () => (width.value = window.innerWidth)
// 内核的运行状态和配置状态每 5 秒读一次：内核停止响应后、后台改了配置后，不用刷新页面就能看到
let kernelTimer: number
onMounted(() => {
  window.addEventListener('resize', onResize)
  refresh()
  startLive()
  kernelTimer = window.setInterval(() => {
    refreshKernel()
    refreshState()
  }, 5000)
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  window.clearInterval(kernelTimer)
  stopLive()
})

async function onCommand(cmd: string) {
  if (cmd === 'logout') {
    await logout()
    router.push('/login')
  }
}
</script>

<style scoped>
.layout {
  height: 100%;
}
.aside {
  background: var(--sidebar-bg);
  border-right: 1px solid var(--border);
  transition: width 0.2s;
  overflow-x: hidden;
}
.main-col {
  min-width: 0;
}
.header {
  display: flex;
  align-items: center;
  gap: 6px;
  background: var(--card-bg);
  border-bottom: 1px solid var(--border);
  padding: 0 12px;
}
.crumb {
  font-weight: 600;
  font-size: 15px;
}
.spacer {
  flex: 1;
}
.kernel {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  color: var(--muted);
  margin-right: 6px;
}
.kernel .dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--el-color-success);
  box-shadow: 0 0 0 3px rgba(103, 194, 58, 0.2);
}
.kernel.down .dot {
  background: var(--el-color-danger);
  box-shadow: 0 0 0 3px rgba(245, 108, 108, 0.2);
}
.main {
  padding: 0;
  overflow-y: auto;
}
</style>
