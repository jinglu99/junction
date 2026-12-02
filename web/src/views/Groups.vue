<template>
  <div class="page">
    <div class="page-head">
      <h2>策略分组</h2>
      <span class="desc">拖动卡片左上角手柄调整顺序；分组可以引用其他分组，也可以从订阅里按名称筛选节点</span>
      <div class="spacer" />
      <el-button :icon="Location" @click="openProbe">探测出口地区</el-button>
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
            <span>
              <b>{{ nodeCount(g) }}</b> 个
              <span class="muted">{{ nodeSample(g) }}</span>
            </span>
          </template>
          <template v-if="refCount(g)">
            <span>被引用</span>
            <span class="muted">{{ refCount(g) }} 处</span>
          </template>
        </div>
      </div>
    </div>

    <!-- 编辑抽屉 -->
    <el-drawer v-model="edit.visible" :title="edit.form.id ? `编辑分组：${edit.origName}` : '新增分组'" size="560px" class="group-drawer">
      <el-alert v-if="edit.form.auto === 'region'" type="success" :closable="false" show-icon title="该分组由出口地区探测自动生成" description="重新探测时 filter 会被覆盖；名称、类型和测速参数可以修改。" style="margin-bottom: 14px" />
      <el-form label-width="96px" :model="edit.form">
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" maxlength="30" />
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
          匹配到的节点 <el-tag size="small" round>{{ preview.length }}</el-tag>
          <span class="muted pv-note">实时预览，按当前订阅内容计算</span>
        </div>
        <el-empty v-if="!preview.length" description="没有匹配到节点，检查 filter 是否正确" :image-size="50" />
        <div v-else class="tag-row">
          <el-tag v-for="n in preview" :key="n.name" size="small" type="info" effect="plain">
            {{ n.name }} <span class="muted">· {{ n.type }}</span>
          </el-tag>
        </div>
      </div>
      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!edit.form.name.trim() || !!regexErr(edit.form.filter) || !!regexErr(edit.form.excludeFilter)" @click="submit">保存</el-button>
      </template>
    </el-drawer>

    <!-- 出口地区探测 -->
    <el-dialog v-model="probe.visible" title="探测出口地区" width="560px" :close-on-click-modal="!probe.running">
      <p class="muted" style="margin-top: 0">
        管理服务逐个节点直接拨号请求 ipinfo.io，不经过内核、不影响正在使用的连接。结果写入草稿，按每个国家生成「订阅名-国家」分组，另有一个「未分类」兜底分组接住新节点和探测失败的节点。
      </p>
      <el-form inline>
        <el-form-item label="订阅">
          <el-select v-model="probe.subId" :disabled="probe.running" style="width: 220px">
            <el-option v-for="s in store.working.subscriptions" :key="s.id" :label="s.name" :value="s.id" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" :loading="probe.running" :disabled="!probe.subId" @click="runProbe">开始探测</el-button>
        </el-form-item>
      </el-form>
      <el-progress v-if="probe.total" :percentage="Math.round((probe.done / probe.total) * 100)" :status="probe.running ? undefined : 'success'" />
      <div v-if="probe.rows.length" class="probe-list">
        <div v-for="r in probe.rows" :key="r.node" class="probe-row">
          <span class="mono">{{ r.node }}</span>
          <el-tag size="small" :type="r.country === 'UNKNOWN' ? 'danger' : 'success'">{{ r.country === 'UNKNOWN' ? '探测失败' : `${COUNTRY_NAME[r.country] ?? r.country} (${r.country})` }}</el-tag>
          <el-tag v-if="r.changed" size="small" type="warning">变化</el-tag>
        </div>
      </div>
      <el-alert v-if="probe.finished" type="success" :closable="false" show-icon title="已写入草稿" :description="`共 ${probe.total} 个节点，${probe.changed} 个与上次不同。分组已更新，确认无误后点顶部「应用」生效。`" style="margin-top: 12px" />
      <template #footer>
        <el-button :disabled="probe.running" @click="probe.visible = false">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import Sortable from 'sortablejs'
import { ElMessageBox } from 'element-plus'
import { Location, Plus, Rank } from '@element-plus/icons-vue'
import * as api from '../api'
import { errorFor, handleError, refresh, save, store } from '../stores/config'
import type { Group, GroupType } from '../types'
import { KERNEL_LABEL } from '../mock/render'
import { GROUP_TYPE_LABEL } from '../utils'
import { COUNTRY_NAME } from '../mock/seed'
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
const nodeCount = (g: Group) => api.previewGroupNodes(g).length
const nodeSample = (g: Group) => {
  const n = api.previewGroupNodes(g).map((x) => x.name)
  return n.length ? `（${n.slice(0, 3).join('、')}${n.length > 3 ? ' …' : ''}）` : ''
}
const refCount = (g: Group) => api.groupReferences(store.working, g.id).length
const regexErr = (s?: string) => {
  if (!s) return ''
  try {
    new RegExp(s)
    return ''
  } catch {
    return '不是合法的正则表达式'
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
function openEdit(g?: Group) {
  edit.form = g ? JSON.parse(JSON.stringify({ ...blank(), ...g })) : blank()
  edit.origName = g?.name ?? ''
  edit.visible = true
}
const preview = computed(() => api.previewGroupNodes(edit.form))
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

// ---- 探测 ----
const probe = reactive({ visible: false, subId: '', running: false, done: 0, total: 0, rows: [] as { node: string; country: string; changed: boolean }[], finished: false, changed: 0 })
function openProbe() {
  Object.assign(probe, { visible: true, running: false, done: 0, total: 0, rows: [], finished: false, changed: 0 })
  probe.subId = probe.subId || store.working.subscriptions.find((s) => s.name === 'JMS')?.id || store.working.subscriptions[0]?.id || ''
}
async function runProbe() {
  Object.assign(probe, { running: true, done: 0, total: 0, rows: [], finished: false, changed: 0 })
  const before = new Map(store.working.nodeRegions.filter((r) => r.subscriptionId === probe.subId).map((r) => [r.nodeName, r.country]))
  try {
    await api.probeRegions(store.version, probe.subId, (done, total, node, country) => {
      probe.done = done
      probe.total = total
      const changed = before.get(node) !== (country === 'UNKNOWN' ? undefined : country)
      if (changed) probe.changed++
      probe.rows.push({ node, country, changed })
    })
    refresh()
    probe.finished = true
  } catch (e) {
    handleError(e)
  } finally {
    probe.running = false
  }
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
.pv-note {
  font-weight: normal;
  font-size: 12px;
}
.probe-list {
  margin-top: 12px;
  max-height: 260px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.probe-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
}
</style>
