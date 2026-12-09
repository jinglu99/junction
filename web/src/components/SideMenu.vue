<template>
  <div class="side">
    <div class="brand" :class="{ collapsed }">
      <Logo :size="28" />
      <span v-if="!collapsed">Junction</span>
    </div>
    <el-menu :default-active="route.path" :collapse="collapsed" router class="menu" @select="emit('navigate')">
      <el-menu-item-group>
        <template #title><span v-if="!collapsed">运行</span></template>
        <el-menu-item v-for="p in RUNTIME_PAGES" :key="p.path" :index="p.path">
          <el-icon><component :is="icons[p.icon]" /></el-icon>
          <template #title>
            <span>{{ p.title }}</span>
            <el-tooltip v-if="p.path === '/settings' && store.kernel.newVersion" :content="`内核有新版本 ${store.kernel.newVersion}`">
              <el-badge is-dot type="danger" class="new-dot" data-testid="settings-new-version" />
            </el-tooltip>
          </template>
        </el-menu-item>
      </el-menu-item-group>
      <el-menu-item-group>
        <template #title><span v-if="!collapsed">配置</span></template>
        <el-menu-item v-for="p in configPages(store.desktop)" :key="p.path" :index="p.path">
          <el-icon><component :is="icons[p.icon]" /></el-icon>
          <template #title>
            <span>{{ p.title }}</span>
          </template>
        </el-menu-item>
      </el-menu-item-group>
    </el-menu>
    <div v-if="!collapsed && store.pending.length" class="pending-hint" @click="router.push('/rules')">
      <el-badge is-dot type="warning" /> {{ store.pending.length }} 处修改未应用
    </div>
  </div>
</template>

<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import * as Icons from '@element-plus/icons-vue'
import { configPages, RUNTIME_PAGES } from '../pages'
import { store } from '../stores/config'
import Logo from './Logo.vue'

defineProps<{ collapsed: boolean }>()
const emit = defineEmits<{ navigate: [] }>()
const route = useRoute()
const router = useRouter()
const icons = Icons as unknown as Record<string, unknown>
</script>

<style scoped>
.side {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: var(--sidebar-bg);
}
.new-dot {
  margin-left: 6px;
  line-height: 1;
}
.brand {
  height: 52px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 18px;
  font-weight: 700;
  font-size: 16px;
  border-bottom: 1px solid var(--border);
}
.brand.collapsed {
  padding: 0;
  justify-content: center;
}
.menu {
  border-right: none;
  flex: 1;
  background: transparent;
}
.pending-hint {
  margin: 10px;
  padding: 8px 10px;
  font-size: 12.5px;
  border-radius: 6px;
  background: var(--el-color-warning-light-9);
  color: var(--el-color-warning-dark-2);
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
