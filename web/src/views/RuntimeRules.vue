<template>
  <div class="page">
    <div class="page-head">
      <el-radio-group v-model="tab" size="small">
        <el-radio-button value="rules">规则 {{ rules.length }}</el-radio-button>
        <el-radio-button value="sets">规则集 {{ sets.length }}</el-radio-button>
      </el-radio-group>
      <el-input v-if="tab === 'rules'" v-model="q" size="small" placeholder="搜索" clearable :prefix-icon="Search" style="width: 220px" />
      <div class="spacer" />
      <span class="desc">内核当前生效的（已应用的版本 #{{ store.appliedRevisionId }}），只读；要修改请到「配置 › 规则」</span>
    </div>

    <el-alert v-if="error" type="warning" :closable="false" show-icon :title="error" style="margin-bottom: 14px" />

    <div v-if="tab === 'rules'" class="card table-card">
      <el-table :data="shown" size="small">
        <el-table-column v-if="!isMobile" label="#" width="56">
          <template #default="{ row }"><span class="muted">{{ row.index + 1 }}</span></template>
        </el-table-column>
        <el-table-column label="类型" :width="isMobile ? 84 : 160">
          <template #default="{ row }"><span class="mono">{{ row.type }}</span></template>
        </el-table-column>
        <el-table-column label="内容" :min-width="isMobile ? 80 : 200">
          <template #default="{ row }"><span class="mono">{{ row.payload || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="目标" :width="isMobile ? 84 : 150" prop="target" show-overflow-tooltip />
        <el-table-column :width="isMobile ? 72 : 110" align="right">
          <template #header>
            {{ isMobile ? '命中' : '命中次数' }}
            <el-tooltip content="内核统计的累计命中次数，应用配置后重新计数"><el-icon class="muted"><InfoFilled /></el-icon></el-tooltip>
          </template>
          <template #default="{ row }"><span class="mono" data-testid="hits">{{ row.hits.toLocaleString() }}</span></template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="最近命中" width="110">
          <template #default="{ row }"><span class="muted">{{ fmtAgo(row.hitAt ? Date.parse(row.hitAt) : 0) }}</span></template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else class="card">
      <el-empty v-if="!sets.length" description="已应用的配置里没有规则集" :image-size="60" />
      <el-table v-else :data="sets" size="small">
        <el-table-column label="名称" :min-width="isMobile ? 100 : 180">
          <template #default="{ row }"><span class="mono">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="类型" width="110" prop="behavior" />
        <el-table-column v-if="!isMobile" label="来源" width="100">
          <template #default="{ row }"><el-tag size="small" effect="plain">{{ row.source }}</el-tag></template>
        </el-table-column>
        <el-table-column label="条目" :width="isMobile ? 70 : 100" align="right">
          <template #default="{ row }">{{ row.entries > 0 ? row.entries.toLocaleString() : '—' }}</template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="更新时间" width="130">
          <template #default="{ row }"><span class="muted">{{ fmtAgo(row.updatedAt) }}</span></template>
        </el-table-column>
        <el-table-column :width="isMobile ? 90 : 100">
          <template #default="{ row }">
            <el-button v-if="row.kind !== 'inline'" link type="primary" :loading="busy === row.id" @click="refresh(row.id, row.name)">立即更新</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-button v-if="sets.some((s) => s.kind !== 'inline')" style="margin-top: 12px" :loading="busy === 'all'" @click="refreshAll">全部更新</el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { InfoFilled, Search } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { getRules, runtimeRules, type RuntimeRuleRow } from '../api/kernel'
import { store } from '../stores/config'
import { fmtAgo } from '../utils'
import type { Snapshot } from '../types'

const tab = ref<'rules' | 'sets'>('rules')
const q = ref('')
const error = ref('')
const applied = ref<Snapshot | null>(null)
const rules = ref<RuntimeRuleRow[]>([])
const sets = ref<SetRow[]>([])

interface SetRow {
  id: string
  name: string
  behavior: string
  kind: string
  source: string
  entries: number
  updatedAt: number
}

let inFlight = false
/** 读取内核里的规则（带命中次数）和规则集状态；内核暂时不可达时保留上次的数据并提示。 */
async function load() {
  if (inFlight) return
  inFlight = true
  try {
    const [kr, a, st] = await Promise.all([
      getRules(),
      api.getApplied().catch((e: unknown) => {
        if (e instanceof api.ApiError && e.status === 404) return null
        throw e
      }),
      api.ruleSetStatus(),
    ])
    applied.value = a ? a.snapshot : null
    rules.value = runtimeRules(kr.rules, applied.value)
    const snap = applied.value
    sets.value = snap
      ? snap.ruleSets.map((r) => ({
          id: r.id,
          name: r.name,
          behavior: r.behavior,
          kind: r.kind,
          source: r.kind === 'inline' ? '手动' : (r.sources.mihomo?.format ?? '—'),
          entries: st.ruleSets[r.id]?.rules ?? 0,
          updatedAt: st.ruleSets[r.id]?.updatedAt ?? 0,
        }))
      : []
    error.value = st.kernelError
  } catch (e) {
    error.value = e instanceof api.ApiError ? e.message : String(e)
  } finally {
    inFlight = false
  }
}

const shown = computed(() => {
  const s = q.value.trim().toLowerCase()
  return s ? rules.value.filter((r) => [r.type, r.payload, r.target].some((x) => x.toLowerCase().includes(s))) : rules.value
})

const busy = ref('')
async function refresh(id: string, name: string) {
  busy.value = id
  try {
    const r = await api.refreshRuleSet(id)
    ElMessage({ type: r.ok ? 'success' : 'warning', message: `「${name}」${r.message}` })
  } catch (e) {
    if (e instanceof api.ApiError) ElMessage.error(e.message)
    else console.error(e)
  } finally {
    busy.value = ''
    await load()
  }
}
/** 逐个更新远程规则集；有失败的逐个提示（内核继续用本地缓存的旧内容）。 */
async function refreshAll() {
  busy.value = 'all'
  const remote = sets.value.filter((s) => s.kind !== 'inline')
  const results = await Promise.all(
    remote.map((s) =>
      api.refreshRuleSet(s.id).then(
        (r) => ({ name: s.name, ...r }),
        (e: unknown) => ({ name: s.name, ok: false, message: e instanceof api.ApiError ? e.message : String(e) }),
      ),
    ),
  )
  busy.value = ''
  await load()
  const failed = results.filter((r) => !r.ok)
  if (failed.length) ElMessage.warning(`有 ${failed.length} 个规则集更新失败：${failed.map((r) => `「${r.name}」${r.message}`).join('；')}`)
  else ElMessage.success('全部规则集已更新')
}

// 手机宽度（≤ 768px）下收窄列、不渲染次要列，让类型、内容、目标和命中次数不用横向滚动就能看到
// （次要列不能只用样式隐藏：表格的列宽不会跟着变，后面的列会错位）
const isMobile = ref(window.innerWidth < 768)
const onResize = () => (isMobile.value = window.innerWidth < 768)

let timer: number
onMounted(() => {
  load()
  timer = window.setInterval(load, 3000)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  window.clearInterval(timer)
  window.removeEventListener('resize', onResize)
})
watch(() => store.appliedRevisionId, load)
</script>

<style scoped>
.table-card {
  padding: 4px;
}
</style>
