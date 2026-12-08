<template>
  <div class="diff-list" :class="{ compact }">
    <el-empty v-if="!items.length" description="没有差异" :image-size="60" />
    <div v-for="(it, i) in items" :key="i" class="item" :class="it.kind">
      <span class="badge">{{ KIND[it.kind] }}</span>
      <span class="entity">{{ ENTITY[it.entity] }}</span>
      <span class="label mono">{{ it.label }}</span>
      <span v-if="it.detail && !compact" class="detail muted">{{ it.detail }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import type { DiffItem } from '../types'

defineProps<{ items: DiffItem[]; compact?: boolean }>()
const KIND = { added: '新增', removed: '删除', modified: '修改', moved: '排序' }
const ENTITY = { subscription: '订阅', group: '分组', ruleset: '规则集', rule: '规则', base: '设置', region: '地区', inbound: '入站' }
</script>

<style scoped>
.diff-list {
  max-height: 420px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.diff-list.compact {
  max-height: 220px;
}
.item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 6px;
  font-size: 13px;
  flex-wrap: wrap;
}
.item.added {
  background: var(--added-bg);
}
.item.removed {
  background: var(--removed-bg);
}
.item.modified,
.item.moved {
  background: var(--el-color-warning-light-9);
}
.badge {
  font-size: 11.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 4px;
  color: #fff;
}
.added .badge {
  background: var(--el-color-success);
}
.removed .badge {
  background: var(--el-color-danger);
}
.modified .badge,
.moved .badge {
  background: var(--el-color-warning);
}
.entity {
  color: var(--muted);
  font-size: 12px;
}
.label {
  font-weight: 500;
}
.detail {
  font-size: 12px;
  margin-left: auto;
}
.removed .label {
  text-decoration: line-through;
}
</style>
