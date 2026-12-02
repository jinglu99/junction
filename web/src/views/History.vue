<template>
  <div class="page">
    <div class="page-head">
      <h2>历史版本</h2>
      <span class="desc">每次应用成功生成一个版本；回滚会把该版本载入草稿并重新应用，生成一个新版本</span>
    </div>

    <div class="layout">
      <div class="card list">
        <div v-for="r in revisions" :key="r.id" class="rev" :class="{ active: r.id === selectedId }" @click="selectedId = r.id">
          <div class="rev-top">
            <span class="rid">#{{ r.id }}</span>
            <el-tag v-if="r.id === store.appliedRevisionId" size="small" type="success">运行中</el-tag>
            <span class="muted time">{{ fmtAgo(r.createdAt) }}</span>
          </div>
          <div class="msg">{{ r.message }}</div>
        </div>
      </div>

      <div v-if="current" class="card detail">
        <div class="detail-head">
          <div>
            <div class="dtitle">#{{ current.id }} · {{ current.message }}</div>
            <div class="muted dtime">{{ fmtTime(current.createdAt) }} · 规则 {{ current.counts.rules }} 条 · 分组 {{ current.counts.groups }} 个 · 订阅 {{ current.counts.subscriptions }} 个</div>
          </div>
          <div class="spacer" />
          <el-select v-model="compareTo" size="small" style="width: 170px">
            <el-option label="对比上一版本" value="prev" />
            <el-option label="对比运行中的版本" value="applied" />
          </el-select>
          <el-button type="warning" :disabled="current.id === store.appliedRevisionId || store.apply.running" @click="restore">回滚到此版本</el-button>
        </div>

        <el-tabs v-model="tab">
          <el-tab-pane :label="`条目差异 (${items.length})`" name="items">
            <p v-if="!baseDetail" class="muted">{{ compareTo === 'applied' ? '这就是运行中的版本。' : '这是第一个版本，没有可对比的版本。' }}</p>
            <DiffList v-else :items="items" />
          </el-tab-pane>
          <el-tab-pane label="YAML 差异" name="yaml">
            <div class="yaml-diff mono">
              <div v-for="(l, i) in yamlDiff" :key="i" class="dl" :class="l.kind">
                <span class="sign">{{ l.kind === 'add' ? '+' : l.kind === 'del' ? '-' : ' ' }}</span>
                <span>{{ l.text }}</span>
              </div>
            </div>
          </el-tab-pane>
          <el-tab-pane label="完整配置" name="full">
            <pre class="yaml mono">{{ current.config }}</pre>
          </el-tab-pane>
        </el-tabs>
        <div class="muted mask-note">订阅地址已打码</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessageBox } from 'element-plus'
import { diffLines } from 'diff'
import * as api from '../api/server'
import type { RevisionDetail, RevisionInfo } from '../api/server'
import type { DiffItem } from '../types'
import { handleError, runRestore, store } from '../stores/config'
import DiffList from '../components/DiffList.vue'
import { fmtAgo, fmtTime } from '../utils'

const revisions = ref<RevisionInfo[]>([])
const selectedId = ref(0)
const tab = ref('items')
const compareTo = ref<'prev' | 'applied'>('prev')
const current = ref<RevisionDetail>()
const baseDetail = ref<RevisionDetail>()
const items = ref<DiffItem[]>([])

async function loadList() {
  try {
    revisions.value = await api.listRevisions()
    if (!revisions.value.some((r) => r.id === selectedId.value)) selectedId.value = store.appliedRevisionId || revisions.value[0]?.id || 0
  } catch (e) {
    handleError(e)
  }
}
onMounted(loadList)
watch(
  () => store.appliedRevisionId,
  async (id) => {
    await loadList()
    selectedId.value = id
  },
)

const baseId = computed(() => {
  const cur = selectedId.value
  if (!cur) return 0
  if (compareTo.value === 'applied') return cur === store.appliedRevisionId ? 0 : store.appliedRevisionId
  return revisions.value.filter((r) => r.id < cur).reduce((m, r) => Math.max(m, r.id), 0)
})

watch(
  [selectedId, baseId],
  async ([id, base]) => {
    if (!id) return
    try {
      const [cur, b, diff] = await Promise.all([api.getRevision(id), base ? api.getRevision(base) : Promise.resolve(undefined), base ? api.revisionDiff(id, base) : Promise.resolve([])])
      if (id !== selectedId.value) return
      current.value = cur
      baseDetail.value = b
      items.value = diff
    } catch (e) {
      handleError(e)
    }
  },
  { immediate: true },
)

const yamlDiff = computed(() => {
  if (!current.value) return []
  const parts = diffLines(baseDetail.value?.config ?? '', current.value.config)
  const out: { kind: 'add' | 'del' | 'ctx'; text: string }[] = []
  for (const p of parts) {
    const lines = p.value.replace(/\n$/, '').split('\n')
    const kind: 'add' | 'del' | 'ctx' = p.added ? 'add' : p.removed ? 'del' : 'ctx'
    if (kind === 'ctx' && lines.length > 6) {
      out.push(...lines.slice(0, 2).map((text) => ({ kind, text })))
      out.push({ kind: 'ctx', text: `  …… 省略 ${lines.length - 4} 行未变化 ……` })
      out.push(...lines.slice(-2).map((text) => ({ kind, text })))
    } else out.push(...lines.map((text) => ({ kind, text }) as const))
  }
  return out
})

async function restore() {
  const r = current.value!
  await ElMessageBox.confirm(`把配置恢复到版本 #${r.id}「${r.message}」？\n当前未应用的草稿会被覆盖；应用失败时草稿保持不变。`, '回滚', { type: 'warning', confirmButtonText: '回滚' })
  await runRestore(r.id)
}
</script>

<style scoped>
.layout {
  display: grid;
  grid-template-columns: 280px 1fr;
  gap: 14px;
  align-items: start;
}
.list {
  padding: 6px;
  max-height: calc(100vh - 190px);
  overflow-y: auto;
}
.rev {
  padding: 10px 12px;
  border-radius: 6px;
  cursor: pointer;
}
.rev:hover {
  background: var(--el-fill-color-light);
}
.rev.active {
  background: var(--el-color-primary-light-9);
}
.rev-top {
  display: flex;
  align-items: center;
  gap: 8px;
}
.rid {
  font-weight: 600;
}
.time {
  margin-left: auto;
  font-size: 12px;
}
.msg {
  font-size: 13px;
  margin-top: 4px;
}
.detail-head {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.detail-head .spacer {
  flex: 1;
}
.dtitle {
  font-weight: 600;
  font-size: 15px;
}
.dtime {
  font-size: 12px;
  margin-top: 4px;
}
.yaml-diff,
.yaml {
  max-height: 560px;
  overflow: auto;
  background: var(--el-fill-color-lighter);
  border-radius: 6px;
  padding: 8px 0;
  margin: 0;
}
.yaml {
  padding: 10px 14px;
  white-space: pre;
}
.dl {
  white-space: pre;
  padding: 0 12px;
  line-height: 1.6;
}
.dl.add {
  background: var(--added-bg);
}
.dl.del {
  background: var(--removed-bg);
}
.sign {
  display: inline-block;
  width: 16px;
  color: var(--muted);
}
.mask-note {
  font-size: 12px;
  margin-top: 8px;
}
@media (max-width: 900px) {
  .layout {
    grid-template-columns: 1fr;
  }
  .list {
    max-height: 240px;
  }
}
</style>
