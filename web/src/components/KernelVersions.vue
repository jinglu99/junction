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
    <div v-if="otherInstalled.length" class="others gap">
      <span class="muted small">其他已安装的版本：</span>
      <el-button v-for="v in otherInstalled" :key="v" size="small" :disabled="!canUpdate" @click="start('switch', v)">切换到 {{ v }}</el-button>
    </div>
    <p v-if="!store.kernel.controlled" class="muted small gap">这个环境没有监管内核的服务，不能在线更新或切换内核版本。</p>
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
      <el-table-column label="" width="120" align="right">
        <template #default="{ row }">
          <el-button v-if="actionOf(row)" size="small" :type="row.newer ? 'primary' : 'default'" plain :disabled="!canUpdate" data-testid="version-action" @click="start(actionOf(row), row.tag)">
            {{ actionText(row) }}
          </el-button>
        </template>
      </el-table-column>
    </el-table>
    <ul v-else class="vlist" data-testid="versions-list">
      <li v-for="v in info?.available ?? []" :key="v.tag" class="vitem" @click="toggle(v.tag)">
        <div class="vhead">
          <span class="mono">{{ v.tag }}</span>
          <el-tag v-for="b in badges(v)" :key="b.text" size="small" :type="b.type" :effect="b.plain ? 'plain' : 'light'" class="tag">{{ b.text }}</el-tag>
          <el-button v-if="actionOf(v)" size="small" :type="v.newer ? 'primary' : 'default'" plain class="vaction" :disabled="!canUpdate" data-testid="version-action" @click.stop="start(actionOf(v), v.tag)">
            {{ actionText(v) }}
          </el-button>
        </div>
        <div class="muted small">{{ fmtTime(Date.parse(v.publishedAt)).slice(0, 10) }} · {{ reasonText(v) }}</div>
        <pre v-if="expanded.has(v.tag)" class="notes">{{ notes(v) }}</pre>
      </li>
    </ul>
    <p class="muted small checked">发布信息更新于 {{ info?.checkedAt ? fmtAgo(info.checkedAt) : '—' }}</p>

    <KernelUpdatePolicy />

    <el-collapse class="history">
      <el-collapse-item :title="`更新历史（${history.length}）`" name="history" data-testid="kernel-updates">
        <p v-if="!history.length" class="muted small">还没有更新过内核</p>
        <ul v-else class="hlist">
          <li v-for="h in history" :key="h.id" data-testid="kernel-update-record">
            <div class="hhead">
              <span class="mono">{{ h.from || '—' }} → {{ h.to }}</span>
              <el-tag size="small" :type="KERNEL_UPDATE_RESULT[h.result].type">{{ KERNEL_UPDATE_RESULT[h.result].text }}</el-tag>
              <el-tag v-if="h.source === 'auto'" size="small" type="info" effect="plain">自动</el-tag>
              <span class="muted small">{{ fmtTime(h.createdAt) }} · 用时 {{ fmtDuration(h.durationMs) }}</span>
            </div>
            <div v-if="h.message" class="muted small hmsg">{{ h.message }}</div>
          </li>
        </ul>
      </el-collapse-item>
    </el-collapse>

    <KernelUpdateDialog ref="dialog" @finished="afterUpdate" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessageBox } from 'element-plus'
import * as api from '../api/server'
import type { KernelUpdateRecord, KernelVersion, KernelVersions } from '../api/server'
import { KERNEL_LABEL } from '../mock/render'
import { handleError, refreshKernel, store } from '../stores/config'
import { fmtAgo, fmtDuration, fmtTime, KERNEL_UPDATE_RESULT, kernelVersionAction, kernelVersionsSummary, newestKernelVersion, releaseNotesText } from '../utils'
import type { KernelName } from '../types'
import KernelUpdateDialog from './KernelUpdateDialog.vue'
import KernelUpdatePolicy from './KernelUpdatePolicy.vue'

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

// ---------- 更新与切换 ----------
const canUpdate = computed(() => store.kernel.controlled)
const actionOf = (v: KernelVersion) => kernelVersionAction(v, active.value)
const actionText = (v: KernelVersion) => (actionOf(v) === 'switch' ? '切换到此版本' : v.newer ? '更新' : '安装并切换')
// 已安装、但不在可用版本列表里的（比如太旧，或取不到发布信息时）
const otherInstalled = computed(() => {
  const listed = new Set((info.value?.available ?? []).map((v) => v.tag))
  return (info.value?.installed ?? []).map((i) => i.version).filter((v) => v !== active.value && !listed.has(v))
})

const dialog = ref<InstanceType<typeof KernelUpdateDialog>>()

async function start(kind: 'update' | 'switch' | '', version: string) {
  if (!kind) return
  const from = active.value
  const what =
    kind === 'update'
      ? `会从 GitHub 下载 ${version}、校验 sha256，并用它校验当前配置；都通过后重启内核。`
      : `${version} 已经装好，不用下载；用它校验当前配置，通过后重启内核。`
  try {
    await ElMessageBox.confirm(
      `${what}重启时所有连接都会断开，DNS 和透明代理中断几秒。${from ? `新版本起不来时会自动切回 ${from}。` : ''}`,
      `${kind === 'update' ? '更新' : '切换'} ${KERNEL_LABEL[kernel.value]} 到 ${version}`,
      { type: 'warning', confirmButtonText: kind === 'update' ? '更新' : '切换', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  await dialog.value?.run(kind, kernel.value, version)
}

const history = ref<KernelUpdateRecord[]>([])
async function loadHistory() {
  try {
    const list = (await api.getKernelUpdates()).filter((h) => h.kernel === kernel.value)
    // 有了新的记录（比如自动更新跑过了）就重新读版本：当前版本和已安装的版本可能变了
    const changed = history.value.length > 0 && list[0]?.id !== history.value[0]?.id
    history.value = list
    if (changed) await Promise.all([load(), refreshKernel(true)])
  } catch (e) {
    handleError(e)
  }
}

async function afterUpdate() {
  await Promise.all([load(), loadHistory(), refreshKernel(true)])
}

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

let timer: number
onMounted(() => {
  window.addEventListener('resize', onResize)
  load()
  loadHistory()
  timer = window.setInterval(loadHistory, 5000)
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  window.clearInterval(timer)
})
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
.others {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.others .el-button + .el-button {
  margin-left: 0;
}
.vaction {
  margin-left: auto;
}
.history {
  margin-top: 12px;
}
.hlist {
  list-style: none;
  margin: 0;
  padding: 0;
}
.hlist li {
  padding: 8px 0;
  border-bottom: 1px solid var(--border);
}
.hlist li:last-child {
  border-bottom: 0;
}
.hhead {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.hmsg {
  margin-top: 2px;
  word-break: break-word;
}
@media (max-width: 768px) {
  .tools {
    gap: 8px;
  }
}
</style>
