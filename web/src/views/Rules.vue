<template>
  <div class="page">
    <div class="page-head">
      <h2>分流规则</h2>
      <span class="desc">从上到下依次匹配，命中第一条即停止；拖动左侧手柄调整顺序</span>
      <div class="spacer" />
      <el-button type="primary" :icon="Plus" @click="openEdit()">新增规则</el-button>
    </div>

    <div class="card test-card">
      <div class="test-row">
        <el-input v-model="testInput" class="test-input" placeholder="输入域名或 IP，测试会命中哪条规则，例如 api.anthropic.com:443" clearable :disabled="!store.kernel.running" @input="onTestInput" @keyup.enter="runTest">
          <template #prepend>命中测试</template>
        </el-input>
        <el-button type="primary" plain :loading="testing" :disabled="!testInput.trim() || !store.kernel.running" @click="runTest">测试</el-button>
      </div>
      <div v-if="testError" class="row-err">{{ testError }}</div>
      <div v-if="testResult" class="test-result" data-testid="rule-test-result">
        <div class="tr-line">
          <el-tag :type="STATE_TYPE[testResult.state]" effect="dark" size="small">{{ STATE_LABEL[testResult.state] }}</el-tag>
          <span class="mono">{{ testTarget }}</span>
          <span v-if="testResult.error" class="muted">{{ testResult.error }}</span>
        </div>
        <div class="tr-line">
          <span class="muted tr-label">命中规则</span>
          <template v-if="testResult.matched">
            <span class="mono">#{{ testResult.matched.order }} {{ testResult.matched.type }}{{ testResult.matched.value ? ',' + testResult.matched.value : '' }} → {{ testResult.matched.target }}</span>
            <el-button link type="primary" size="small" @click="locate(testResult.matched.id)">定位</el-button>
          </template>
          <span v-else-if="testResult.rule" class="mono">
            {{ testResult.rule }}{{ testResult.payload ? `(${testResult.payload})` : '' }}
            <span class="muted">（不在当前已应用的规则里）</span>
          </span>
          <span v-else class="muted">没有经过规则：内核当前是全局或直连模式</span>
        </div>
        <div class="tr-line">
          <span class="muted tr-label">出口</span>
          <span>{{ [...testResult.chains].reverse().join(' → ') || '—' }}</span>
        </div>
      </div>
      <div class="muted test-note">
        测的是内核当前运行的配置（版本 #{{ store.appliedRevisionId }}），会向目标发起一次连接后立即断开；按来源 IP、进程匹配的规则，测到的是管理服务自己。
        <span v-if="store.pending.length" class="pending-note">当前有 {{ store.pending.length }} 处修改未应用，测试不包含它们。</span>
      </div>
    </div>

    <div class="card">
      <div class="toolbar">
        <el-input v-model="search" placeholder="搜索值、目标分组或备注" clearable :prefix-icon="Search" style="width: 240px" />
        <el-select v-model="typeFilter" placeholder="全部类型" clearable style="width: 160px">
          <el-option v-for="t in RULE_TYPES" :key="t" :label="t" :value="t" />
        </el-select>
        <span class="muted count">共 {{ rules.length }} 条，启用 {{ rules.filter((r) => r.enabled).length }} 条</span>
        <div class="spacer" />
        <template v-if="selected.length">
          <span class="muted">已选 {{ selected.length }} 条</span>
          <el-button size="small" @click="batchEnable(true)">启用</el-button>
          <el-button size="small" @click="batchEnable(false)">停用</el-button>
          <el-popconfirm :title="`删除选中的 ${selected.length} 条规则？`" @confirm="batchDelete">
            <template #reference><el-button size="small" type="danger" plain>删除</el-button></template>
          </el-popconfirm>
        </template>
      </div>
      <el-alert v-if="filtering" type="info" :closable="false" show-icon title="筛选状态下不能拖动排序" style="margin-bottom: 10px" />

      <div v-if="isMobile" class="m-list">
        <div v-for="row in view" :key="row.id" class="m-item" :class="rowClass({ row })">
          <div class="m-top">
            <span class="muted">#{{ indexOf(row) }}</span>
            <span class="mono type">{{ row.type }}</span>
            <div class="spacer" />
            <el-switch :model-value="row.enabled" size="small" @change="toggle(row)" />
          </div>
          <div class="m-val">
            <span class="mono">{{ row.value || '—' }}</span>
            <el-tag v-if="row.noResolve" size="small" type="info" class="nr">no-resolve</el-tag>
          </div>
          <div v-if="errorFor('rule', row.id)" class="row-err">{{ errorFor('rule', row.id) }}</div>
          <div class="m-bottom">
            <TargetTag :id="row.target" />
            <span class="muted note-m">{{ row.note }}</span>
            <div class="spacer" />
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
            <el-popconfirm title="删除这条规则？" @confirm="remove(row)">
              <template #reference><el-button link type="danger">删除</el-button></template>
            </el-popconfirm>
          </div>
        </div>
        <div class="muted m-tip">手机上不支持拖动排序，请在电脑上调整顺序</div>
      </div>

      <el-table
        v-else
        :key="tableKey"
        ref="tableRef"
        :data="view"
        row-key="id"
        size="default"
        :row-class-name="rowClass"
        @selection-change="(rows: Rule[]) => (selected = rows)"
      >
        <el-table-column type="selection" width="36" />
        <el-table-column width="44">
          <template #default>
            <el-icon class="drag-handle" :class="{ disabled: filtering }"><Rank /></el-icon>
          </template>
        </el-table-column>
        <el-table-column label="#" width="48">
          <template #default="{ row }">
            <span class="muted">{{ indexOf(row) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="启用" width="64">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled" size="small" @change="toggle(row)" />
          </template>
        </el-table-column>
        <el-table-column label="类型" width="150">
          <template #default="{ row }">
            <span class="mono type">{{ row.type }}</span>
          </template>
        </el-table-column>
        <el-table-column label="值" min-width="200">
          <template #default="{ row }">
            <span class="mono">{{ row.value || '—' }}</span>
            <el-tag v-if="row.noResolve" size="small" type="info" class="nr">no-resolve</el-tag>
            <div v-if="errorFor('rule', row.id)" class="row-err">{{ errorFor('rule', row.id) }}</div>
          </template>
        </el-table-column>
        <el-table-column label="目标" width="140">
          <template #default="{ row }"><TargetTag :id="row.target" /></template>
        </el-table-column>
        <el-table-column label="备注" min-width="120" class-name="hide-mobile" label-class-name="hide-mobile">
          <template #default="{ row }"><span class="muted">{{ row.note }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="110" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
            <el-popconfirm title="删除这条规则？" @confirm="remove(row)">
              <template #reference><el-button link type="danger">删除</el-button></template>
            </el-popconfirm>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="edit.visible" :title="edit.form.id ? '编辑规则' : '新增规则'" width="520px">
      <el-form label-width="86px" :model="edit.form">
        <el-form-item label="类型">
          <el-select v-model="edit.form.type" filterable style="width: 100%">
            <el-option v-for="t in RULE_TYPES" :key="t" :label="t" :value="t">
              <span class="mono">{{ t }}</span>
              <span class="muted opt-desc">{{ TYPE_DESC[t] }}</span>
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item v-if="edit.form.type !== 'MATCH'" label="值" :error="valueError">
          <el-select v-if="edit.form.type === 'RULE-SET'" v-model="edit.form.value" filterable placeholder="选择规则集" style="width: 100%">
            <el-option v-for="r in store.working.ruleSets" :key="r.id" :label="r.name" :value="r.name">
              <span>{{ r.name }}</span><span class="muted opt-desc">{{ r.behavior }}</span>
            </el-option>
          </el-select>
          <el-select v-else-if="edit.form.type === 'GEOIP'" v-model="edit.form.value" filterable allow-create placeholder="国家代码" style="width: 100%">
            <el-option v-for="c in ['CN', 'HK', 'JP', 'US', 'SG', 'TW', 'LAN', 'private']" :key="c" :label="c" :value="c" />
          </el-select>
          <el-input v-else v-model="edit.form.value" :placeholder="PLACEHOLDER[edit.form.type] ?? ''" class="mono" />
        </el-form-item>
        <el-form-item label="目标">
          <TargetSelect v-model="edit.form.target" />
        </el-form-item>
        <el-form-item v-if="IP_RULE_TYPES.includes(edit.form.type)" label="no-resolve">
          <el-checkbox v-model="edit.form.noResolve">不为匹配此规则而解析域名</el-checkbox>
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="edit.form.note" placeholder="可选" maxlength="40" />
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="edit.form.enabled" />
        </el-form-item>
        <el-form-item v-if="!edit.form.id && edit.form.type !== 'MATCH'" label="位置">
          <span class="muted">插入到 MATCH 之前，保存后可拖动调整</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!!valueError" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import Sortable from 'sortablejs'
import { Plus, Rank, Search } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { errorFor, handleError, save, store } from '../stores/config'
import { IP_RULE_TYPES, RULE_TYPES, type Rule } from '../types'
import TargetTag from '../components/TargetTag.vue'
import TargetSelect from '../components/TargetSelect.vue'

const TYPE_DESC: Record<string, string> = {
  DOMAIN: '完整域名',
  'DOMAIN-SUFFIX': '域名后缀',
  'DOMAIN-KEYWORD': '域名关键字',
  'DOMAIN-REGEX': '域名正则',
  GEOSITE: 'GeoSite 分类',
  'IP-CIDR': 'IPv4 网段',
  'IP-CIDR6': 'IPv6 网段',
  GEOIP: 'IP 归属国家',
  'SRC-IP-CIDR': '来源 IP 网段',
  'DST-PORT': '目标端口',
  'PROCESS-NAME': '进程名',
  'RULE-SET': '引用规则集',
  MATCH: '兜底规则',
}
const PLACEHOLDER: Record<string, string> = {
  DOMAIN: 'www.example.com',
  'DOMAIN-SUFFIX': 'example.com',
  'DOMAIN-KEYWORD': 'google',
  'DOMAIN-REGEX': '^.*\\.example\\.com$',
  GEOSITE: 'cn',
  'IP-CIDR': '10.0.0.0/8',
  'IP-CIDR6': '2001:db8::/32',
  'SRC-IP-CIDR': '192.168.1.45/32',
  'DST-PORT': '443 或 8000-9000',
  'PROCESS-NAME': 'Telegram',
}

const route = useRoute()
const isMobile = ref(window.innerWidth < 768)
const onResize = () => (isMobile.value = window.innerWidth < 768)
window.addEventListener('resize', onResize)
onBeforeUnmount(() => window.removeEventListener('resize', onResize))
const rules = computed(() => [...store.working.rules].sort((a, b) => a.order - b.order))
const search = ref('')
const typeFilter = ref('')
const filtering = computed(() => !!search.value.trim() || !!typeFilter.value)
const view = computed(() => {
  const q = search.value.trim().toLowerCase()
  return rules.value.filter((r) => {
    if (typeFilter.value && r.type !== typeFilter.value) return false
    if (!q) return true
    const target = store.working.groups.find((g) => g.id === r.target)?.name ?? r.target
    return [r.value, r.note, target, r.type].some((x) => x.toLowerCase().includes(q))
  })
})
const indexOf = (r: Rule) => rules.value.indexOf(r) + 1
const selected = ref<Rule[]>([])
const highlight = ref<string | null>(null)
function locate(id: string) {
  highlight.value = id
  search.value = ''
  typeFilter.value = ''
  nextTick(() => document.querySelector('.el-table .row-hit')?.scrollIntoView({ behavior: 'smooth', block: 'center' }))
}
watch(
  () => route.query.focus,
  (f) => f && locate(f as string),
  { immediate: true },
)

function rowClass({ row }: { row: Rule }) {
  const cls: string[] = []
  if (errorFor('rule', row.id)) cls.push('row-error')
  if (highlight.value === row.id) cls.push('row-hit')
  if (!row.enabled) cls.push('row-disabled')
  return cls.join(' ')
}

// ---- 拖拽排序 ----
const tableRef = ref()
const tableKey = ref(0)
let sortable: Sortable | null = null
function initSortable() {
  sortable?.destroy()
  const tbody = tableRef.value?.$el.querySelector('.el-table__body-wrapper tbody') as HTMLElement | null
  if (!tbody) return
  sortable = Sortable.create(tbody, {
    handle: '.drag-handle',
    animation: 150,
    filter: '.disabled',
    onEnd: async (e) => {
      if (filtering.value || e.oldIndex === undefined || e.newIndex === undefined || e.oldIndex === e.newIndex) return
      const list = [...rules.value]
      const [moved] = list.splice(e.oldIndex, 1)
      list.splice(e.newIndex, 0, moved)
      const next = list.map((r, i) => ({ ...r, order: i + 1 }))
      tableKey.value++
      await save((v) => api.putRules(v, next), '顺序已调整')
      await nextTick()
      initSortable()
    },
  })
}
onMounted(() => nextTick(initSortable))
onBeforeUnmount(() => sortable?.destroy())
watch([tableKey, isMobile], () => nextTick(initSortable))

// ---- 编辑 ----
const blank = (): Rule => ({ id: '', order: 0, type: 'DOMAIN-SUFFIX', value: '', target: store.working.groups[0]?.id ?? 'DIRECT', noResolve: false, enabled: true, note: '' })
const edit = reactive({ visible: false, form: blank() })
function openEdit(r?: Rule) {
  edit.form = r ? { ...r } : blank()
  edit.visible = true
}
const valueError = computed(() => {
  const f = edit.form
  if (f.type === 'MATCH') return ''
  if (!f.value.trim()) return ''
  if (f.type === 'IP-CIDR' && !/^\d+\.\d+\.\d+\.\d+\/\d+$/.test(f.value)) return '格式应为 a.b.c.d/n'
  if (f.type === 'DOMAIN-REGEX') {
    try {
      new RegExp(f.value)
    } catch {
      return '不是合法的正则表达式'
    }
  }
  return ''
})
watch(
  () => [edit.form, edit.form.type] as const,
  ([f, t], [oldF, old]) => {
    // 打开另一条规则是整份换掉表单，不算改类型
    if (f !== oldF) return
    if (t !== old && (t === 'RULE-SET' || old === 'RULE-SET' || t === 'MATCH')) edit.form.value = ''
    if (!IP_RULE_TYPES.includes(t)) edit.form.noResolve = false
  },
)
async function submit() {
  const r = await save((v) => api.putRules(v, api.withRule(rules.value, { ...edit.form, value: edit.form.value.trim() })))
  if (r !== undefined) edit.visible = false
}

async function toggle(r: Rule) {
  await save((v) => api.putRules(v, api.withRule(rules.value, { ...r, enabled: !r.enabled })), r.enabled ? '已停用' : '已启用')
}
async function remove(r: Rule) {
  await save((v) => api.putRules(v, api.withoutRules(rules.value, [r.id])), '已删除')
}
async function batchDelete() {
  await save((v) => api.putRules(v, api.withoutRules(rules.value, selected.value.map((r) => r.id))), '已删除')
}
async function batchEnable(on: boolean) {
  const ids = new Set(selected.value.map((r) => r.id))
  const next = rules.value.map((r) => (ids.has(r.id) ? { ...r, enabled: on } : r))
  await save((v) => api.putRules(v, next), on ? '已启用' : '已停用')
}

// ---- 命中测试：经内核的代理端口对目标发起一次连接，读出命中的规则和出口 ----
const STATE_LABEL: Record<api.RuleTestState, string> = { connected: '连接成功', rejected: '已拒绝', failed: '连接失败' }
const STATE_TYPE: Record<api.RuleTestState, 'success' | 'danger' | 'warning'> = { connected: 'success', rejected: 'danger', failed: 'warning' }
const testInput = ref('')
const testing = ref(false)
const testError = ref('')
const testResult = ref<api.RuleTestResult>()
const testTarget = computed(() => {
  const parsed = api.parseRuleTarget(testInput.value)
  return typeof parsed === 'string' ? '' : parsed.host.includes(':') ? `[${parsed.host}]:${parsed.port}` : `${parsed.host}:${parsed.port}`
})
function onTestInput() {
  testError.value = ''
  testResult.value = undefined
}
async function runTest() {
  const parsed = api.parseRuleTarget(testInput.value)
  if (typeof parsed === 'string') {
    testError.value = parsed
    testResult.value = undefined
    return
  }
  testError.value = ''
  testing.value = true
  try {
    testResult.value = await api.testRule(parsed.host, parsed.port)
  } catch (e) {
    testResult.value = undefined
    handleError(e)
  } finally {
    testing.value = false
  }
}
</script>

<style scoped>
.test-card {
  margin-bottom: 14px;
}
.test-row {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.test-input {
  flex: 1;
  min-width: 220px;
}
.test-result {
  margin-top: 10px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  font-size: 13px;
}
.test-result.rejected {
  border-color: var(--el-color-danger-light-5);
}
.tr-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  word-break: break-all;
}
.tr-label {
  min-width: 56px;
}
.test-note {
  margin-top: 8px;
  font-size: 12px;
  line-height: 1.6;
}
.pending-note {
  color: var(--el-color-warning-dark-2);
}
.toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
.toolbar .spacer {
  flex: 1;
}
.count {
  font-size: 13px;
}
.type {
  font-weight: 500;
}
.nr {
  margin-left: 6px;
}
.row-err {
  color: var(--el-color-danger);
  font-size: 12px;
  margin-top: 2px;
}
.m-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.m-item {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.m-item.row-error {
  border-color: var(--el-color-danger);
  background: var(--removed-bg);
}
.m-item.row-hit {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}
.m-item.row-disabled {
  opacity: 0.5;
}
.m-top,
.m-bottom {
  display: flex;
  align-items: center;
  gap: 8px;
}
.m-top .spacer,
.m-bottom .spacer {
  flex: 1;
}
.m-val {
  word-break: break-all;
}
.note-m {
  font-size: 12px;
}
.m-tip {
  font-size: 12px;
  text-align: center;
  padding: 6px 0;
}
.drag-handle.disabled {
  cursor: not-allowed;
  opacity: 0.3;
}
.opt-desc {
  float: right;
  font-size: 12px;
  margin-left: 16px;
}
</style>
