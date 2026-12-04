<template>
  <div class="page">
    <div class="page-head">
      <h2>规则集</h2>
      <span class="desc">规则里用 RULE-SET 引用。远程规则集由内核按间隔自动更新；手动规则集在这里逐行编辑，随应用生效</span>
      <div class="spacer" />
      <el-button :icon="EditPen" @click="openEdit(undefined, undefined, 'inline')">新建手动规则集</el-button>
      <el-button type="primary" :icon="Plus" @click="openEdit()">添加远程规则集</el-button>
    </div>

    <el-alert v-if="status.kernelError" type="warning" :closable="false" show-icon :title="status.kernelError" style="margin-bottom: 12px" />
    <div class="card">
      <div class="card-title">已添加 <el-tag size="small" round>{{ list.length }}</el-tag></div>
      <el-table :data="list" :row-class-name="rowClass">
        <el-table-column label="名称" min-width="170">
          <template #default="{ row }">
            <span class="mono strong">{{ row.name }}</span>
            <el-tag v-if="isNew(row)" size="small" type="warning" class="ml">待应用</el-tag>
            <div v-if="errorFor('ruleset', row.id)" class="err">{{ errorFor('ruleset', row.id) }}</div>
          </template>
        </el-table-column>
        <el-table-column label="behavior" width="100">
          <template #default="{ row }"><el-tag size="small" effect="plain">{{ row.behavior }}</el-tag></template>
        </el-table-column>
        <el-table-column label="来源" width="190">
          <template #default="{ row }">
            <div v-if="row.kind === 'inline'" class="srcs">
              <el-tag size="small" type="warning">手动编辑</el-tag>
              <span class="muted small">两个内核均以内联方式渲染</span>
            </div>
            <div v-else class="srcs">
              <el-tooltip v-for="k in KERNELS" :key="k" :content="row.sources[k] ? row.sources[k].url : `缺少 ${KERNEL_LABEL[k]} 地址`">
                <el-tag size="small" :type="row.sources[k] ? (k === store.kernel.active ? 'success' : 'info') : k === store.kernel.active ? 'danger' : 'info'" :effect="row.sources[k] ? 'light' : 'plain'">
                  {{ KERNEL_LABEL[k] }} · {{ row.sources[k]?.format ?? '缺失' }}
                </el-tag>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="条目" width="90" align="right">
          <template #default="{ row }">{{ row.kind === 'inline' ? inlineCount(row.entries ?? []) : meta(row)?.rules ? meta(row)!.rules.toLocaleString() : '—' }}</template>
        </el-table-column>
        <el-table-column label="更新" width="100" class-name="hide-mobile" label-class-name="hide-mobile">
          <template #default="{ row }"><span class="muted">{{ row.kind === 'inline' ? '随应用生效' : fmtAgo(meta(row)?.updatedAt ?? 0) }}</span></template>
        </el-table-column>
        <el-table-column label="经分组拉取" width="110" class-name="hide-mobile" label-class-name="hide-mobile">
          <template #default="{ row }">
            <span v-if="row.kind === 'inline'" class="muted">—</span>
            <TargetTag v-else-if="row.viaGroup" :id="row.viaGroup" />
            <span v-else class="muted">直连</span>
          </template>
        </el-table-column>
        <el-table-column label="引用" width="70">
          <template #default="{ row }">
            <span :class="refs(row) ? '' : 'muted'">{{ refs(row) }} 条</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="160" fixed="right">
          <template #default="{ row }">
            <el-button v-if="row.kind === 'remote'" link type="primary" :loading="refreshing === row.id" :disabled="isNew(row)" @click="doRefresh(row)">更新</el-button>
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" :disabled="refs(row) > 0" :title="refs(row) ? '仍被规则引用' : ''" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <div class="card-title">常用规则集 <span class="muted sub">MetaCubeX/meta-rules-dat，同时提供 mrs（mihomo）和 srs（sing-box）</span></div>
      <div class="presets">
        <div v-for="p in RULESET_PRESETS" :key="p.name" class="preset" :class="{ added: added(p.name) }">
          <div class="pname mono">{{ p.name }}</div>
          <div class="muted pdesc">{{ p.desc }}</div>
          <div class="pfoot">
            <el-tag size="small" effect="plain">{{ p.behavior }}</el-tag>
            <span class="muted cnt">{{ p.entries.toLocaleString() }} 条</span>
            <div class="spacer" />
            <el-button v-if="added(p.name)" size="small" text disabled>已添加</el-button>
            <el-button v-else size="small" type="primary" plain @click="openEdit(undefined, p)">添加</el-button>
          </div>
        </div>
      </div>
    </div>

    <el-dialog v-model="edit.visible" :title="edit.form.id ? `编辑规则集：${edit.origName}` : edit.form.kind === 'inline' ? '新建手动规则集' : '添加远程规则集'" :width="edit.form.kind === 'inline' ? '720px' : '600px'">
      <el-form label-width="96px">
        <el-form-item label="来源">
          <el-radio-group v-if="!edit.form.id" v-model="edit.form.kind">
            <el-radio-button value="remote">远程（订阅 URL）</el-radio-button>
            <el-radio-button value="inline">手动编辑</el-radio-button>
          </el-radio-group>
          <el-tag v-else :type="edit.form.kind === 'inline' ? 'warning' : 'info'">{{ edit.form.kind === 'inline' ? '手动编辑' : '远程' }}</el-tag>
        </el-form-item>
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" class="mono" />
          <div v-if="edit.form.id && edit.form.name !== edit.origName && refs(edit.form)" class="muted tip">改名会同时更新引用它的 {{ refs(edit.form) }} 条规则</div>
        </el-form-item>
        <el-form-item label="behavior">
          <el-radio-group v-model="edit.form.behavior">
            <el-radio-button value="domain">domain</el-radio-button>
            <el-radio-button value="ipcidr">ipcidr</el-radio-button>
            <el-radio-button value="classical">classical</el-radio-button>
          </el-radio-group>
        </el-form-item>

        <template v-if="edit.form.kind === 'inline'">
          <el-form-item label="内容" :error="entryIssues.length ? ' ' : ''">
            <div class="inline-edit">
              <el-input v-model="edit.entriesText" type="textarea" :rows="12" class="mono" :placeholder="INLINE_HELP[edit.form.behavior].join('\n')" spellcheck="false" />
              <div class="inline-side">
                <div class="muted side-title">写法（{{ edit.form.behavior }}）</div>
                <div v-for="h in INLINE_HELP[edit.form.behavior]" :key="h" class="help-item">
                  <div class="mono help-line">{{ h.split(/\s{2,}/)[0] }}</div>
                  <div v-if="h.split(/\s{2,}/)[1]" class="muted help-desc">{{ h.split(/\s{2,}/)[1] }}</div>
                </div>
                <el-divider />
                <div>有效条目 <b>{{ validCount }}</b> 条</div>
                <el-button size="small" :icon="Upload" style="margin-top: 8px" @click="fileInput?.click()">从文件导入</el-button>
                <input ref="fileInput" type="file" accept=".txt,.list,.conf,.yaml" style="display: none" @change="importFile" />
              </div>
            </div>
            <div v-if="entryIssues.length" class="issues">
              <div v-for="(e, i) in entryIssues.slice(0, 6)" :key="i" class="issue-line">{{ e.line ? `第 ${e.line} 行：` : '' }}{{ e.message }}</div>
              <div v-if="entryIssues.length > 6" class="muted small">还有 {{ entryIssues.length - 6 }} 处错误</div>
            </div>
            <div v-else-if="validCount > 5000" class="muted small warn">条目较多（{{ validCount }} 条），会直接写进配置文件，建议改用远程规则集</div>
          </el-form-item>
        </template>

        <template v-else>
        <div v-for="k in KERNELS" :key="k" class="src-box" :class="{ cur: k === store.kernel.active }">
          <div class="src-head">
            <el-switch v-model="edit.enabled[k]" size="small" />
            <b>{{ KERNEL_LABEL[k] }}</b>
            <el-tag v-if="k === store.kernel.active" size="small" type="success">当前内核</el-tag>
            <span v-if="!edit.enabled[k]" class="muted tip">未填写；切换到 {{ KERNEL_LABEL[k] }} 时该规则集会报不兼容</span>
          </div>
          <template v-if="edit.enabled[k]">
            <el-form-item label="地址" required>
              <el-input v-model="edit.src[k].url" class="mono" placeholder="https://..." />
            </el-form-item>
            <el-form-item label="格式" :error="k === 'mihomo' ? formatErr : ''">
              <el-radio-group v-model="edit.src[k].format">
                <el-radio-button v-for="f in FORMATS[k]" :key="f" :value="f">{{ f }}</el-radio-button>
              </el-radio-group>
            </el-form-item>
          </template>
        </div>

        <el-form-item label="更新间隔">
          <el-select v-model="edit.form.interval" style="width: 160px">
            <el-option label="6 小时" :value="21600" />
            <el-option label="12 小时" :value="43200" />
            <el-option label="1 天" :value="86400" />
            <el-option label="7 天" :value="604800" />
          </el-select>
        </el-form-item>
        <el-form-item label="经分组拉取">
          <TargetSelect v-model="edit.form.viaGroup" groups-only clearable placeholder="不设置则直连拉取（GitHub 通常需要代理）" />
        </el-form-item>
        </template>
        <el-form-item v-if="!edit.form.id" label="同时添加规则">
          <div class="also">
            <el-switch v-model="edit.addRule" />
            <template v-if="edit.addRule">
              <span class="mono muted">RULE-SET,{{ edit.form.name || '…' }} →</span>
              <div style="width: 180px"><TargetSelect v-model="edit.ruleTarget" /></div>
            </template>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!canSave" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { EditPen, Plus, Upload } from '@element-plus/icons-vue'
import { INLINE_HELP, inlineCount, validateInline } from '../mock/inline'
import * as api from '../api/server'
import { errorFor, handleError, save, store } from '../stores/config'
import type { KernelName, MihomoRuleSetFormat, Rule, RuleSet, SingboxRuleSetFormat } from '../types'
import { metaSources, RULESET_PRESETS, type RuleSetPreset } from '../mock/seed'
import { KERNEL_LABEL } from '../mock/render'
import { fmtAgo } from '../utils'
import TargetTag from '../components/TargetTag.vue'
import TargetSelect from '../components/TargetSelect.vue'

const KERNELS: KernelName[] = ['mihomo', 'singbox']
const FORMATS: Record<KernelName, string[]> = { mihomo: ['mrs', 'yaml', 'text'], singbox: ['srs', 'json'] }

const list = computed(() => store.working.ruleSets)
const rowClass = ({ row }: { row: RuleSet }) => (errorFor('ruleset', row.id) ? 'row-error' : '')
const status = ref<Awaited<ReturnType<typeof api.ruleSetStatus>>>({ ruleSets: {}, applied: [], kernelError: '' })
async function loadStatus() {
  try {
    status.value = await api.ruleSetStatus()
  } catch (e) {
    handleError(e)
  }
}
onMounted(loadStatus)
watch(() => [store.version, store.appliedRevisionId], loadStatus)
const meta = (r: RuleSet) => status.value.ruleSets[r.id]
const isNew = (r: RuleSet) => !status.value.applied.includes(r.id)
const refs = (r: Pick<RuleSet, 'id'>) => {
  const name = store.working.ruleSets.find((x) => x.id === r.id)?.name
  return store.working.rules.filter((x) => x.type === 'RULE-SET' && x.value === name).length
}
const added = (name: string) => list.value.some((r) => r.name === name)

const refreshing = ref('')
async function doRefresh(r: RuleSet) {
  refreshing.value = r.id
  try {
    const res = await api.refreshRuleSet(r.id)
    ElMessage({ type: res.ok ? 'success' : 'warning', message: `「${r.name}」${res.message}` })
    await loadStatus()
  } catch (e) {
    handleError(e)
  } finally {
    refreshing.value = ''
  }
}
async function remove(r: RuleSet) {
  await ElMessageBox.confirm(`删除规则集「${r.name}」？`, '删除规则集', { type: 'warning', confirmButtonText: '删除' })
  await save((v) => api.deleteRuleSet(v, r.id), '已删除')
}

const blank = (): RuleSet => ({ id: '', name: '', kind: 'remote', behavior: 'domain', interval: 86400, viaGroup: undefined, sources: {} })
const fileInput = ref<HTMLInputElement>()
const edit = reactive({
  entriesText: '',
  visible: false,
  form: blank(),
  origName: '',
  addRule: true,
  ruleTarget: '',
  enabled: { mihomo: true, singbox: true } as Record<KernelName, boolean>,
  src: { mihomo: { url: '', format: 'mrs' }, singbox: { url: '', format: 'srs' } } as Record<KernelName, { url: string; format: string }>,
})
function openEdit(r?: RuleSet, preset?: RuleSetPreset, kind: RuleSet['kind'] = 'remote') {
  const base: RuleSet = r ? JSON.parse(JSON.stringify(r)) : preset ? { ...blank(), name: preset.name, behavior: preset.behavior, sources: metaSources(preset.path), viaGroup: store.working.groups.find((g) => g.id === 'g_select')?.id } : { ...blank(), kind }
  edit.entriesText = (base.entries ?? []).join('\n')
  edit.form = base
  edit.origName = r?.name ?? ''
  edit.addRule = !r
  edit.ruleTarget = preset?.name.includes('cn') || preset?.name.includes('private') ? 'DIRECT' : (store.working.groups[0]?.id ?? 'DIRECT')
  edit.enabled = { mihomo: !r || !!base.sources.mihomo, singbox: !r || !!base.sources.singbox }
  edit.src = {
    mihomo: { url: base.sources.mihomo?.url ?? '', format: base.sources.mihomo?.format ?? 'mrs' },
    singbox: { url: base.sources.singbox?.url ?? '', format: base.sources.singbox?.format ?? 'srs' },
  }
  edit.visible = true
}
const formatErr = computed(() => (edit.enabled.mihomo && edit.src.mihomo.format === 'mrs' && edit.form.behavior === 'classical' ? 'mrs 格式只支持 domain / ipcidr' : ''))
const entryLines = computed(() => edit.entriesText.split('\n'))
const entryIssues = computed(() => (edit.form.kind === 'inline' ? validateInline(edit.form.behavior, entryLines.value) : []))
const validCount = computed(() => inlineCount(entryLines.value))
async function importFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  const text = await f.text()
  const lines = text.split(/\r?\n/).map((l) => l.replace(/^\s*-\s*['"]?|['"]?\s*$/g, '')).filter((l) => l && !/^payload:/.test(l))
  edit.entriesText = [edit.entriesText.trim(), ...lines].filter(Boolean).join('\n')
  ;(e.target as HTMLInputElement).value = ''
  ElMessage.success(`已导入 ${lines.length} 行，请检查后保存`)
}
const canSave = computed(() => {
  if (!edit.form.name.trim()) return false
  if (edit.form.kind === 'inline') return !entryIssues.value.length
  if (formatErr.value) return false
  if (!edit.enabled.mihomo && !edit.enabled.singbox) return false
  return KERNELS.every((k) => !edit.enabled[k] || edit.src[k].url.trim())
})
async function submit() {
  const sources: RuleSet['sources'] = {}
  if (edit.form.kind === 'remote' && edit.enabled.mihomo) sources.mihomo = { url: edit.src.mihomo.url.trim(), format: edit.src.mihomo.format as MihomoRuleSetFormat }
  if (edit.form.kind === 'remote' && edit.enabled.singbox) sources.singbox = { url: edit.src.singbox.url.trim(), format: edit.src.singbox.format as SingboxRuleSetFormat }
  const inline = edit.form.kind === 'inline'
  const r: RuleSet = {
    ...edit.form,
    name: edit.form.name.trim(),
    viaGroup: inline ? undefined : edit.form.viaGroup || undefined,
    sources,
    entries: inline ? entryLines.value.map((l) => l.trimEnd()).filter((l, i, a) => l.trim() || (i > 0 && i < a.length - 1)) : undefined,
    interval: inline ? 0 : edit.form.interval,
  }
  const ok = await save((v) => api.saveRuleSet(v, r))
  if (ok === undefined) return
  if (!edit.form.id && edit.addRule) {
    const rule: Rule = { id: '', order: 0, type: 'RULE-SET', value: r.name, target: edit.ruleTarget, noResolve: r.behavior === 'ipcidr', enabled: true, note: '' }
    await save((v) => api.putRules(v, api.withRule(store.working.rules, rule)), '已同时添加规则')
  }
  edit.visible = false
}
</script>

<style scoped>
.strong {
  font-weight: 600;
}
.ml {
  margin-left: 6px;
}
.err {
  color: var(--el-color-danger);
  font-size: 12px;
}
.srcs {
  display: flex;
  flex-direction: column;
  gap: 3px;
  align-items: flex-start;
}
.sub {
  font-weight: normal;
  font-size: 12px;
}
.presets {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
  gap: 10px;
}
.preset {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.preset.added {
  opacity: 0.55;
}
.pname {
  font-weight: 600;
}
.pdesc {
  font-size: 12.5px;
}
.pfoot {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
}
.pfoot .spacer {
  flex: 1;
}
.cnt {
  font-size: 12px;
}
.tip {
  font-size: 12px;
}
.small {
  font-size: 12px;
}
.inline-edit {
  display: grid;
  grid-template-columns: 1fr 230px;
  gap: 12px;
  width: 100%;
}
.inline-edit :deep(textarea) {
  font-family: var(--mono);
  font-size: 12.5px;
  line-height: 1.6;
}
.inline-side {
  font-size: 12.5px;
  line-height: 1.6;
}
.side-title {
  margin-bottom: 4px;
}
.help-item {
  margin-bottom: 4px;
}
.help-line {
  font-size: 11.5px;
  color: var(--el-text-color-regular);
  word-break: break-all;
}
.help-desc {
  font-size: 11.5px;
}
.issues {
  margin-top: 6px;
  width: 100%;
}
.issue-line {
  color: var(--el-color-danger);
  font-size: 12.5px;
  line-height: 1.6;
}
.warn {
  margin-top: 6px;
}
.src-box {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px 2px;
  margin-bottom: 12px;
}
.src-box.cur {
  border-color: var(--el-color-success-light-5);
}
.src-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}
.also {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
</style>
