<template>
  <div class="page">
    <div class="page-head">
      <h2>策略分组</h2>
      <span class="desc">拖动卡片左上角手柄调整顺序；分组可以引用其他分组，也可以从订阅里按名称筛选节点</span>
      <div class="spacer" />
      <el-tooltip :disabled="canProbeAtAll" :content="probeDisabledReason">
        <span><el-button :icon="Location" :disabled="!canProbeAtAll" @click="openProbe">探测出口地区</el-button></span>
      </el-tooltip>
      <el-button type="primary" :icon="Plus" @click="openEdit()">新增分组</el-button>
    </div>

    <div ref="gridRef" class="grid-cards">
      <div v-for="g in groups" :key="g.id" :data-id="g.id" class="card gcard" :class="{ err: errorFor('group', g.id), focus: focus === g.id }">
        <div class="ghead">
          <el-icon class="drag-handle"><Rank /></el-icon>
          <span class="gname">{{ g.name }}</span>
          <el-tag size="small" effect="plain">{{ GROUP_TYPE_LABEL[g.type] }}</el-tag>
          <el-tooltip v-if="!typeSupported(g.type)" :content="`当前内核 ${kernelLabel} 不支持${GROUP_TYPE_LABEL[g.type]}，应用时会报错，请改成手动选择或自动测速`">
            <el-tag size="small" type="danger">{{ kernelLabel }} 不支持</el-tag>
          </el-tooltip>
          <el-tooltip v-if="g.auto" :content="g.auto === 'region' ? '由出口地区探测自动生成，重新探测时会更新 filter' : '兜底分组：没探测到地区的节点、订阅新增的节点会自动落在这里'">
            <el-tag size="small" :type="g.auto === 'region' ? 'success' : 'warning'">{{ g.auto === 'region' ? '自动·地区' : '自动·兜底' }}</el-tag>
          </el-tooltip>
          <div class="spacer" />
          <el-button link type="primary" @click="openEdit(g)">编辑</el-button>
          <el-button link type="danger" @click="remove(g)">删除</el-button>
        </div>
        <div v-if="errorFor('group', g.id)" class="gerr">{{ errorFor('group', g.id) }}</div>
      <div v-if="g.auto" class="muted gauto">{{ g.auto === 'region' ? '按出口地区自动生成' : '兜底：没探测到地区的新节点落在这里' }}</div>
        <div class="kv">
          <template v-if="g.members.length">
            <span>成员</span>
            <div class="tag-row">
              <TargetTag v-for="m in g.members" :id="m" :key="m" />
            </div>
          </template>
          <template v-if="g.providers.length">
            <span>订阅</span>
            <div class="tag-row">
              <el-tag v-for="p in g.providers" :key="p" size="small" type="info">{{ subName(p) }}</el-tag>
            </div>
          </template>
          <template v-if="g.filter">
            <span>filter</span>
            <span class="mono ellipsis" :title="g.filter">{{ g.filter }}</span>
          </template>
          <template v-if="g.excludeFilter">
            <span>exclude</span>
            <span class="mono ellipsis" :title="g.excludeFilter">{{ g.excludeFilter }}</span>
          </template>
          <template v-if="g.providers.length">
            <span>节点</span>
            <span class="gnodes">
              <b>{{ cardNodes[g.id]?.length ?? '…' }}</b> 个
              <span class="muted">{{ sample(cardNodes[g.id]) }}</span>
            </span>
          </template>
          <template v-if="refCount(g)">
            <span>被引用</span>
            <span class="muted">{{ refCount(g) }} 处</span>
          </template>
        </div>
      </div>
    </div>

    <!-- 出口地区探测 -->
    <el-dialog v-model="probe.visible" title="探测出口地区" width="600px" :close-on-click-modal="!probe.running" :close-on-press-escape="!probe.running" :show-close="!probe.running">
      <template v-if="!probe.running && !probe.done">
        <p class="muted probe-tip">经订阅里的每个节点访问一次 ipinfo.io，读出出口所在的国家，再按地区生成分组。节点多时要等几分钟；结果先写进工作副本，应用之后才生效。</p>
        <el-radio-group v-model="probe.subId" class="probe-list">
          <el-radio v-for="s in probeSubs" :key="s.id" :value="s.id" :disabled="!!probeBlock(s)" border>
            <span>{{ s.name }}</span>
            <span v-if="probeBlock(s)" class="muted probe-block">{{ probeBlock(s) }}</span>
          </el-radio>
        </el-radio-group>
      </template>
      <template v-else>
        <div class="probe-status" data-testid="probe-status">
          <span v-if="probe.running">正在探测 {{ probe.results.length }} / {{ probe.total || '…' }} 个节点</span>
          <span v-else>共 {{ probe.results.length }} 个节点：{{ probeSummary(probe.results) }}</span>
        </div>
        <el-progress v-if="probe.running" :percentage="probePercent" :stroke-width="8" />
        <div class="probe-rows">
          <div v-for="r in probe.results" :key="r.name" class="probe-row">
            <span class="mono probe-name">{{ r.name }}</span>
            <el-tag v-if="r.country" size="small" type="success" effect="plain">{{ r.region }}</el-tag>
            <el-tooltip v-else :content="r.error" placement="top"><el-tag size="small" type="info">未知</el-tag></el-tooltip>
          </div>
        </div>
        <el-alert v-if="probe.outcome && !probe.outcome.ok" type="warning" :closable="false" show-icon :title="probe.outcome.message" style="margin-top: 12px" />
        <template v-if="probe.outcome?.ok">
          <div class="probe-report">
            <span class="muted">分组</span>
            <el-tag v-for="g in reportGroups" :key="g" size="small">{{ g }}</el-tag>
          </div>
          <p v-if="unknownCount" class="muted probe-tip">没探测到地区的 {{ unknownCount }} 个节点在兜底分组里。</p>
          <el-alert v-for="(issue, i) in probe.outcome.report?.issues ?? []" :key="i" type="warning" :closable="false" show-icon :title="issue" style="margin-top: 8px" />
          <p class="probe-tip">这些分组现在只在工作副本里，应用之后才生效。</p>
        </template>
      </template>
      <template #footer>
        <template v-if="!probe.running && !probe.done">
          <el-button @click="probe.visible = false">取消</el-button>
          <el-button type="primary" :disabled="!probeTarget || !!probeBlock(probeTarget)" @click="runProbe">开始探测</el-button>
        </template>
        <template v-else-if="!probe.running">
          <el-button @click="probe.visible = false">关闭</el-button>
          <el-button v-if="probe.outcome?.ok" type="primary" @click="goApply">去应用</el-button>
        </template>
      </template>
    </el-dialog>

    <!-- 编辑抽屉 -->
    <el-drawer v-model="edit.visible" :title="edit.form.id ? `编辑分组：${edit.origName}` : '新增分组'" size="560px" class="group-drawer">
      <el-alert v-if="edit.form.auto" type="success" :closable="false" show-icon title="该分组由出口地区探测自动生成" description="重新探测时节点筛选会被覆盖；类型和测速参数可以修改，名称是固定的。" style="margin-bottom: 14px" />
      <el-form label-width="96px" :model="edit.form">
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" maxlength="30" :disabled="!!edit.form.auto" />
        </el-form-item>
        <el-form-item label="类型">
          <el-radio-group v-model="edit.form.type">
            <el-tooltip v-for="(l, k) in GROUP_TYPE_LABEL" :key="k" :disabled="typeSupported(k as GroupType)" :content="`当前内核 ${kernelLabel} 不支持${l}`">
              <el-radio-button :value="k" :disabled="!typeSupported(k as GroupType)">{{ l }}</el-radio-button>
            </el-tooltip>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="成员">
          <el-select v-model="edit.form.members" multiple filterable placeholder="其他分组 / DIRECT / REJECT（按选择顺序排列）" style="width: 100%">
            <el-option-group label="分组">
              <el-option v-for="g in groups.filter((x) => x.id !== edit.form.id)" :key="g.id" :label="g.name" :value="g.id" />
            </el-option-group>
            <el-option-group label="内置">
              <el-option label="DIRECT" value="DIRECT" />
              <el-option label="REJECT" value="REJECT" />
            </el-option-group>
          </el-select>
        </el-form-item>
        <el-form-item label="订阅">
          <el-select v-model="edit.form.providers" multiple placeholder="从哪些订阅取节点" style="width: 100%">
            <el-option v-for="s in store.working.subscriptions" :key="s.id" :label="s.name" :value="s.id" :disabled="!s.enabled">
              {{ s.name }}<span v-if="!s.enabled" class="muted">（已停用）</span>
            </el-option>
          </el-select>
        </el-form-item>
        <template v-if="edit.form.providers.length">
          <el-form-item label="filter" :error="regexErr(edit.form.filter)">
            <el-input v-model="edit.form.filter" class="mono" placeholder="节点名正则，例如 香港|HK" :disabled="edit.form.auto === 'region'" clearable />
            <div v-if="!store.kernel.caps.groupFilter" class="muted unit-tip">当前内核 {{ kernelLabel }} 不支持按名称筛选，渲染时由管理服务筛选并展开成节点列表</div>
          </el-form-item>
          <el-form-item label="exclude" :error="regexErr(edit.form.excludeFilter)">
            <el-input v-model="edit.form.excludeFilter" class="mono" placeholder="排除的节点名正则，例如 剩余|到期" :disabled="!!edit.form.auto" clearable />
          </el-form-item>
        </template>
        <template v-if="edit.form.type !== 'select'">
          <el-form-item label="测速地址">
            <el-input v-model="edit.form.testUrl" placeholder="https://www.gstatic.com/generate_204" />
          </el-form-item>
          <el-form-item label="测速间隔">
            <el-input-number v-model="edit.form.testInterval" :min="30" :step="60" controls-position="right" />
            <span class="muted unit">秒</span>
          </el-form-item>
          <el-form-item v-if="edit.form.type === 'url-test'" label="容差">
            <el-input-number v-model="edit.form.tolerance" :min="0" :step="10" controls-position="right" />
            <span class="muted unit">毫秒，延迟差小于该值时不切换</span>
          </el-form-item>
        </template>
      </el-form>

      <div v-if="edit.form.providers.length" class="preview">
        <div class="card-title">
          匹配到的节点 <el-tag size="small" round>{{ preview.nodes.length }}</el-tag>
          <span class="muted pv-note">按订阅内容实时计算（待应用的预检内容优先）</span>
        </div>
        <div v-if="preview.missing.length" class="muted pv-note">还没有内容的订阅：{{ preview.missing.join('、') }}（预检或应用后显示）</div>
        <el-empty v-if="!preview.nodes.length" description="没有匹配到节点，检查 filter 是否正确" :image-size="50" />
        <div v-else class="tag-row">
          <el-tag v-for="n in preview.nodes" :key="n.subscription + n.name" size="small" type="info" effect="plain">
            {{ n.name }} <span class="muted">· {{ n.type }}</span>
          </el-tag>
        </div>
      </div>
      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!edit.form.name.trim()" @click="submit">保存</el-button>
      </template>
    </el-drawer>

  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import Sortable from 'sortablejs'
import { ElMessageBox } from 'element-plus'
import { Location, Plus, Rank } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { errorFor, handleError, refresh, runApply, save, store } from '../stores/config'
import type { Group, GroupType, Subscription } from '../types'
import { KERNEL_LABEL } from '../mock/render'
import { GROUP_TYPE_LABEL, probeSummary } from '../utils'
import TargetTag from '../components/TargetTag.vue'

const route = useRoute()
const focus = ref('')
watch(
  () => route.query.focus,
  (f) => {
    if (!f) return
    focus.value = f as string
    nextTick(() => document.querySelector('.gcard.focus')?.scrollIntoView({ behavior: 'smooth', block: 'center' }))
  },
  { immediate: true },
)
const groups = computed(() => [...store.working.groups].sort((a, b) => a.order - b.order))
const kernelLabel = computed(() => KERNEL_LABEL[store.kernel.active])
const typeSupported = (t: GroupType) => store.kernel.caps.groupTypes.includes(t)
const subName = (id: string) => store.working.subscriptions.find((s) => s.id === id)?.name ?? '（已删除）'
const refCount = (g: Group) => api.groupReferences(store.working, g.id).length

// ---- 节点预览 ----
type Nodes = Awaited<ReturnType<typeof api.previewGroupNodes>>['nodes']
const cardNodes = ref<Record<string, Nodes>>({})
const sample = (n?: Nodes) => (n?.length ? `（${n.slice(0, 3).map((x) => x.name).join('、')}${n.length > 3 ? ' …' : ''}）` : '')
async function loadCardNodes() {
  const out: Record<string, Nodes> = {}
  await Promise.all(
    groups.value
      .filter((g) => g.providers.length)
      .map(async (g) => {
        try {
          out[g.id] = (await api.previewGroupNodes(g)).nodes
        } catch {
          // 预览失败不影响页面，卡片上显示“…”
        }
      }),
  )
  cardNodes.value = out
}
onMounted(loadCardNodes)
watch(() => store.version, loadCardNodes)
const regexErr = (s?: string) => {
  if (!s) return ''
  try {
    new RegExp(s)
    return ''
  } catch {
    // 只是提示：内核用 regexp2，支持 (?i) 等浏览器不认识的写法，是否合法以保存时服务端的检查为准
    return '浏览器无法解析这个正则，保存时会按内核的语法再检查'
  }
}

// ---- 排序 ----
const gridRef = ref<HTMLElement>()
let sortable: Sortable | null = null
onMounted(() =>
  nextTick(() => {
    if (!gridRef.value) return
    sortable = Sortable.create(gridRef.value, {
      handle: '.drag-handle',
      animation: 150,
      onEnd: async (e) => {
        if (e.oldIndex === undefined || e.oldIndex === e.newIndex) return
        const ids = Array.from(gridRef.value!.children).map((el) => (el as HTMLElement).dataset.id!)
        // 把 DOM 还原，交给 Vue 按新顺序重新渲染
        e.from.removeChild(e.item)
        e.from.insertBefore(e.item, e.from.children[e.oldIndex] ?? null)
        await save((v) => api.reorderGroups(v, ids), '顺序已调整')
      },
    })
  }),
)
onBeforeUnmount(() => sortable?.destroy())

// ---- 编辑 ----
const blank = (): Group => ({ id: '', name: '', type: 'select', members: [], providers: [], filter: '', excludeFilter: '', testUrl: 'https://www.gstatic.com/generate_204', testInterval: 300, tolerance: 50, order: 0 })
const edit = reactive({ visible: false, form: blank(), origName: '' })
const preview = ref<{ nodes: Nodes; missing: string[] }>({ nodes: [], missing: [] })
let previewTimer: number | undefined
watch(
  () => [edit.visible, edit.form.providers.join(), edit.form.filter, edit.form.excludeFilter],
  () => {
    window.clearTimeout(previewTimer)
    if (!edit.visible || !edit.form.providers.length) return
    previewTimer = window.setTimeout(async () => {
      try {
        preview.value = await api.previewGroupNodes(edit.form)
      } catch {
        preview.value = { nodes: [], missing: [] }
      }
    }, 300)
  },
)
function openEdit(g?: Group) {
  edit.form = g ? JSON.parse(JSON.stringify({ ...blank(), ...g })) : blank()
  edit.origName = g?.name ?? ''
  edit.visible = true
}
async function submit() {
  const f = { ...edit.form, name: edit.form.name.trim(), filter: edit.form.filter || undefined, excludeFilter: edit.form.excludeFilter || undefined }
  if (!f.providers.length) {
    f.filter = undefined
    f.excludeFilter = undefined
  }
  const r = await save((v) => api.saveGroup(v, f))
  if (r !== undefined) edit.visible = false
}
async function remove(g: Group) {
  await ElMessageBox.confirm(`删除分组「${g.name}」？`, '删除分组', { type: 'warning', confirmButtonText: '删除' })
  await save((v) => api.deleteGroup(v, g.id), '已删除')
}

// ---- 出口地区探测：经订阅里的每个节点请求探测地址，按出口所在的国家生成分组（决策 D13） ----
const probe = reactive({ visible: false, subId: '', running: false, done: false, total: 0, results: [] as api.ProbeNodeResult[], outcome: undefined as api.ProbeOutcome | undefined })
const subStatus = ref<Record<string, api.SubscriptionStatus>>({})
async function loadSubStatus() {
  try {
    subStatus.value = (await api.subscriptionStatus()).subscriptions
  } catch {
    // 读不到订阅状态时先按可以探测处理，服务端会再检查一遍
  }
}
onMounted(loadSubStatus)
watch(() => [store.version, store.appliedRevisionId], loadSubStatus)

const probeSubs = computed(() => store.working.subscriptions)
const probeTarget = computed(() => probeSubs.value.find((s) => s.id === probe.subId))
/** 现在不能探测的原因；可以探测时为空 */
function probeBlock(s: Subscription): string {
  if (!s.enabled) return '订阅已停用'
  const pending = subStatus.value[s.id]?.pending
  if (pending === 'new' || pending === 'url') return '应用之后才能探测'
  return ''
}
const probeDisabledReason = computed(() => {
  if (!store.kernel.caps.providers) return '当前内核 sing-box 下订阅由管理服务拉取，出口地区探测暂不支持'
  return probeSubs.value.length ? '' : '先添加订阅并应用一次，才能探测出口地区'
})
const canProbeAtAll = computed(() => !probeDisabledReason.value)
const probePercent = computed(() => (probe.total ? Math.min(100, Math.round((probe.results.length / probe.total) * 100)) : 0))
const reportGroups = computed(() => probe.outcome?.report?.groups ?? [])
const unknownCount = computed(() => probe.outcome?.report?.unknown?.length ?? 0)

function openProbe() {
  Object.assign(probe, { visible: true, running: false, done: false, total: 0, results: [], outcome: undefined })
  probe.subId = probeSubs.value.find((s) => !probeBlock(s))?.id ?? ''
  loadSubStatus()
}
async function runProbe() {
  const sub = probeTarget.value
  if (!sub) return
  Object.assign(probe, { running: true, done: false, total: 0, results: [], outcome: undefined })
  try {
    probe.outcome = await api.probeRegions(store.version, sub.id, (n) => (probe.total = n), (r) => probe.results.push(r))
  } catch (e) {
    handleError(e)
  } finally {
    probe.running = false
    probe.done = true
  }
  if (probe.outcome?.ok) {
    await refresh()
    loadSubStatus()
  }
}
async function goApply() {
  probe.visible = false
  await runApply()
}

</script>

<style scoped>
.gcard {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.gcard.err {
  border-color: var(--el-color-danger);
  background: var(--el-color-danger-light-9);
}
.gcard.focus {
  border-color: var(--el-color-primary);
  box-shadow: 0 0 0 2px var(--el-color-primary-light-7);
}
.ghead {
  display: flex;
  align-items: center;
  gap: 8px;
}
.gname {
  font-weight: 600;
  font-size: 15px;
  white-space: nowrap;
}
.ghead .el-tag {
  flex-shrink: 0;
}
.ghead .spacer {
  flex: 1;
}
.gerr {
  color: var(--el-color-danger);
  font-size: 12.5px;
}
.gnodes {
  overflow-wrap: anywhere;
}
.ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.unit-tip {
  font-size: 12px;
  line-height: 1.5;
  margin-top: 4px;
}
.gauto {
  font-size: 12px;
}
.probe-tip {
  margin: 0 0 12px;
  font-size: 13px;
  line-height: 1.6;
}
.probe-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  align-items: stretch;
}
.probe-list :deep(.el-radio.is-bordered) {
  margin: 0;
  height: auto;
  padding: 10px 14px;
  white-space: normal;
}
.probe-block {
  margin-left: 8px;
  font-size: 12px;
}
.probe-status {
  font-size: 14px;
  margin-bottom: 10px;
}
.probe-rows {
  max-height: 320px;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 4px 0;
  margin-top: 10px;
}
.probe-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 5px 12px;
}
.probe-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.probe-report {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 12px;
}
.unit {
  margin-left: 8px;
  font-size: 12px;
}
.preview {
  margin-top: 10px;
  padding: 12px;
  border-radius: 8px;
  border: 1px dashed var(--border);
}
</style>
