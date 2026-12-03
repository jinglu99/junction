<template>
  <div class="card">
    <div class="head">
      <div class="card-title">内核版本 <span class="muted small">{{ KERNEL_LABEL[kernel] }}</span></div>
      <div class="tools">
        <el-checkbox v-model="prerelease" data-testid="versions-prerelease" @change="load()">含预发布版</el-checkbox>
        <el-button size="small" :loading="loading" data-testid="versions-refresh" @click="load(true)">检查更新</el-button>
      </div>
    </div>
    <p class="muted small gap" data-testid="versions-summary">{{ info ? kernelVersionsSummary(info) : '正在读取…' }}</p>
    <el-alert v-if="info?.error" type="warning" :closable="false" show-icon :title="info.error" class="gap" />
    <el-alert v-else-if="newest" type="success" :closable="false" show-icon :title="`有新版本 ${newest}`" class="gap" />

    <!-- 电脑上用表格；手机宽度下表格放不下，改成一行一个版本的列表 -->
    <el-table v-if="!isMobile" :data="info?.available ?? []" size="small" row-key="tag" data-testid="versions-table">
      <el-table-column type="expand">
        <template #default="{ row }">
          <pre class="notes">{{ notes(row) }}</pre>
        </template>
      </el-table-column>
      <el-table-column label="版本" min-width="220">
        <template #default="{ row }">
          <span class="mono">{{ row.tag }}</span>
          <el-tag v-for="b in badges(row)" :key="b.text" size="small" :type="b.type" :effect="b.plain ? 'plain' : 'light'" class="tag">{{ b.text }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="发布时间" width="120">
        <template #default="{ row }">{{ fmtTime(Date.parse(row.publishedAt)).slice(0, 10) }}</template>
      </el-table-column>
      <el-table-column label="说明" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ reasonText(row) }}</template>
      </el-table-column>
    </el-table>
    <ul v-else class="vlist" data-testid="versions-list">
      <li v-for="v in info?.available ?? []" :key="v.tag" class="vitem" @click="toggle(v.tag)">
        <div class="vhead">
          <span class="mono">{{ v.tag }}</span>
          <el-tag v-for="b in badges(v)" :key="b.text" size="small" :type="b.type" :effect="b.plain ? 'plain' : 'light'" class="tag">{{ b.text }}</el-tag>
        </div>
        <div class="muted small">{{ fmtTime(Date.parse(v.publishedAt)).slice(0, 10) }} · {{ reasonText(v) }}</div>
        <pre v-if="expanded.has(v.tag)" class="notes">{{ notes(v) }}</pre>
      </li>
    </ul>
    <p class="muted small checked">发布信息更新于 {{ info?.checkedAt ? fmtAgo(info.checkedAt) : '—' }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import * as api from '../api/server'
import type { KernelVersion, KernelVersions } from '../api/server'
import { KERNEL_LABEL } from '../mock/render'
import { handleError, store } from '../stores/config'
import { fmtAgo, fmtTime, kernelVersionsSummary, newestKernelVersion, releaseNotesText } from '../utils'
import type { KernelName } from '../types'

const kernel = computed<KernelName>(() => store.kernel.active)
const info = ref<KernelVersions>()
const loading = ref(false)
const prerelease = ref(false)
// 正在运行的那个版本算“当前”；内核没响应时退回 current 链接指向的版本
const active = computed(() => info.value?.running || info.value?.current || '')
const newest = computed(() => (info.value ? newestKernelVersion(info.value) : ''))

async function load(refresh = false) {
  loading.value = true
  try {
    info.value = await api.getKernelVersions(kernel.value, { prerelease: prerelease.value, refresh })
  } catch (e) {
    handleError(e)
  } finally {
    loading.value = false
  }
}

function badges(v: KernelVersion): { text: string; type: 'success' | 'info' | 'warning'; plain?: boolean }[] {
  const out: { text: string; type: 'success' | 'info' | 'warning'; plain?: boolean }[] = []
  if (v.tag === active.value) out.push({ text: '当前', type: 'success' })
  else if (v.installed) out.push({ text: '已安装', type: 'info' })
  if (v.newer) out.push({ text: '更新', type: 'warning' })
  if (v.prerelease) out.push({ text: '预发布', type: 'info', plain: true })
  return out
}

function reasonText(v: KernelVersion): string {
  return v.reason || (v.prerelease ? '预发布版，可能不稳定' : v.tag === active.value ? '正在运行' : '稳定版')
}

const notes = (v: KernelVersion) => releaseNotesText(v.notes) || '这个版本没有发布说明'

// 手机上的列表：点一行展开或收起发布说明
const expanded = ref(new Set<string>())
function toggle(tag: string) {
  const next = new Set(expanded.value)
  if (!next.delete(tag)) next.add(tag)
  expanded.value = next
}

// 手机宽度（≤ 768px）下不用表格
const isMobile = ref(window.innerWidth < 768)
const onResize = () => (isMobile.value = window.innerWidth < 768)

onMounted(() => {
  window.addEventListener('resize', onResize)
  load()
})
onBeforeUnmount(() => window.removeEventListener('resize', onResize))
</script>

<style scoped>
.small {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 12px;
}
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}
.tools {
  display: flex;
  align-items: center;
  gap: 12px;
}
.tag {
  margin-left: 6px;
}
.notes {
  margin: 0;
  padding: 4px 12px 4px 48px;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: inherit;
  font-size: 13px;
  line-height: 1.7;
}
.checked {
  margin: 10px 0 0;
}
.vlist {
  list-style: none;
  margin: 0;
  padding: 0;
}
.vitem {
  padding: 10px 0;
  border-bottom: 1px solid var(--border);
  cursor: pointer;
}
.vitem:last-child {
  border-bottom: 0;
}
.vhead {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 2px;
}
.vitem .tag {
  margin-left: 0;
}
.vitem .notes {
  padding: 8px 0 0;
}
@media (max-width: 768px) {
  .tools {
    gap: 8px;
  }
}
</style>
