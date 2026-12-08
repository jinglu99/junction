<template>
  <el-dialog v-model="a.visible" :title="a.title" width="560px" :close-on-click-modal="!a.running" :show-close="!a.running" append-to-body>
    <el-steps direction="vertical" :active="activeIndex" :process-status="a.ok === false ? 'error' : 'process'" :finish-status="'success'" class="steps">
      <el-step v-for="s in APPLY_STEPS" :key="s.key" :title="stepLabel(s.key, s.label)" />
    </el-steps>

    <el-result v-if="a.ok === true && !a.running" icon="success" :title="`已生效 · 版本 #${a.revisionId}`" :sub-title="store.kernel.caps.hotReload ? '内核没有重启，分组选择已保留' : 'sing-box 已重载，分组选择已保留'" class="result" />

    <div v-if="a.ok === false" class="errors">
      <div class="err-title"><el-icon><CircleCloseFilled /></el-icon> {{ a.step === 'write-cache' ? '下载失败' : '校验失败' }}，配置未生效，草稿已保留</div>
      <div v-for="(e, i) in a.errors" :key="i" class="err">
        <el-tag size="small" type="danger" effect="plain">{{ ENTITY[e.entity] }}</el-tag>
        <span class="mono">{{ e.message }}</span>
        <span v-if="e.line" class="muted line">第 {{ e.line }} 行</span>
        <el-button v-if="link(e)" link type="primary" size="small" @click="go(e)">去修改</el-button>
      </div>
    </div>

    <div v-if="a.notices.length" class="notices">
      <el-alert v-for="(n, i) in a.notices" :key="i" :type="n.level" :title="n.title" :description="n.detail" :closable="false" show-icon>
        <template v-if="n.rollbackTo" #default>
          <div>{{ n.detail }}</div>
          <el-button size="small" type="danger" plain style="margin-top: 6px" @click="rollback(n.rollbackTo!)">回滚到版本 #{{ n.rollbackTo }}</el-button>
        </template>
      </el-alert>
    </div>

    <template v-if="!a.running" #footer>
      <el-button @click="a.visible = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { CircleCloseFilled } from '@element-plus/icons-vue'
import { APPLY_STEPS, runRestore, store } from '../stores/config'
import type { ValidationError } from '../types'

const a = store.apply
const router = useRouter()
const ENTITY = { rule: '规则', group: '分组', subscription: '订阅', ruleset: '规则集', base: '通用设置', 'raw-mihomo': 'mihomo 覆盖', 'raw-singbox': 'sing-box 覆盖', inbound: '入站' }
const PAGE: Record<string, string> = { rule: '/rules', group: '/groups', subscription: '/subscriptions', ruleset: '/rulesets', base: '/advanced', 'raw-mihomo': '/advanced', 'raw-singbox': '/advanced', inbound: '/inbounds' }
const stepLabel = (key: string, label: string) => {
  if (key === 'reload' && !store.kernel.caps.hotReload) return '重载内核（SIGHUP，会短暂断网）'
  if (key === 'validate') return store.kernel.active === 'mihomo' ? '内核校验（mihomo -t）' : '内核校验（sing-box check）'
  if (key === 'write-cache' && !store.kernel.caps.providers) return '写入节点（管理服务展开订阅）'
  return label
}

const activeIndex = computed(() => {
  if (a.ok === true) return APPLY_STEPS.length
  const i = APPLY_STEPS.findIndex((s) => s.key === a.step)
  return i < 0 ? 0 : i
})

const link = (e: ValidationError) => PAGE[e.entity]
function go(e: ValidationError) {
  a.visible = false
  router.push({ path: PAGE[e.entity], query: e.id ? { focus: e.id } : {} })
}
function rollback(id: number) {
  runRestore(id)
}
</script>

<style scoped>
.steps {
  height: 250px;
  margin: 0 0 0 10px;
}
.result {
  padding: 10px 0 0;
}
.errors {
  margin-top: 12px;
  padding: 12px;
  border-radius: 6px;
  background: var(--el-color-danger-light-9);
}
.err-title {
  font-weight: 600;
  color: var(--el-color-danger);
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 8px;
}
.err {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
  flex-wrap: wrap;
}
.line {
  font-size: 12px;
}
.notices {
  margin-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
</style>
