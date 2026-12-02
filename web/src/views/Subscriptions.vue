<template>
  <div class="page">
    <div class="page-head">
      <h2>订阅</h2>
      <span class="desc">{{ store.kernel.caps.providers ? '节点由内核按更新间隔自动拉取，更新时不重启内核' : '当前内核 sing-box 没有订阅 provider：由管理服务按间隔拉取，节点有变化时在空闲时段重载内核' }}；修改地址前会先预检</span>
      <div class="spacer" />
      <el-button type="primary" :icon="Plus" @click="openEdit()">添加订阅</el-button>
    </div>

    <div class="grid-cards">
      <div v-for="s in subs" :key="s.id" class="card scard" :class="{ err: errorFor('subscription', s.id), off: !s.enabled }">
        <div class="shead">
          <span class="sname">{{ s.name }}</span>
          <el-tag v-if="!s.enabled" size="small" type="info">已停用</el-tag>
          <el-tag v-if="isNew(s)" size="small" type="warning">新增，待应用</el-tag>
          <el-tag v-else-if="urlChanged(s)" size="small" type="warning">地址已修改，待应用</el-tag>
          <div class="spacer" />
          <el-switch :model-value="s.enabled" size="small" @change="toggle(s)" />
        </div>
        <div class="url mono" :title="'点「编辑」可查看完整地址'">{{ maskUrl(s.url) }}</div>
        <div v-if="errorFor('subscription', s.id)" class="serr">{{ errorFor('subscription', s.id) }}</div>

        <div class="stats">
          <div>
            <div class="num">{{ nodeCount(s) }}</div>
            <div class="muted lbl">节点<span v-if="s.filter">（已过滤）</span></div>
          </div>
          <div>
            <div class="num">{{ fmtInterval(s.interval) }}</div>
            <div class="muted lbl">更新间隔</div>
          </div>
          <div>
            <div class="num small">{{ fmtAgo(info(s)?.updatedAt ?? 0) }}</div>
            <div class="muted lbl">上次更新</div>
          </div>
        </div>

        <template v-if="info(s)?.userinfo">
          <el-progress :percentage="usedPct(s)" :stroke-width="8" :show-text="false" :status="usedPct(s) > 85 ? 'exception' : undefined" />
          <div class="usage muted">
            <span>已用 {{ fmtBytes(used(s)) }} / {{ fmtBytes(info(s)!.userinfo!.total) }}</span>
            <span>到期 {{ expire(s) }}</span>
          </div>
        </template>
        <el-alert v-if="info(s)?.lastError" type="warning" :closable="false" :title="info(s)!.lastError" show-icon />

        <div class="kv small">
          <template v-if="s.filter">
            <span>filter</span>
            <span class="mono">{{ s.filter }}</span>
          </template>
          <template v-if="s.viaGroup">
            <span>经分组拉取</span>
            <TargetTag :id="s.viaGroup" />
          </template>
          <template v-if="usedBy(s).length">
            <span>被引用</span>
            <span class="muted">{{ usedBy(s).join('、') }}</span>
          </template>
        </div>

        <div class="actions">
          <el-button size="small" :icon="Refresh" :loading="refreshing === s.id" :disabled="isNew(s) || !s.enabled" @click="doRefresh(s)">立即更新</el-button>
          <el-button size="small" @click="openEdit(s)">编辑</el-button>
          <el-tooltip :disabled="!usedBy(s).length" :content="`被 ${usedBy(s).join('、')} 引用，需先从分组中移除`">
            <span>
              <el-button size="small" type="danger" plain :disabled="!!usedBy(s).length" @click="remove(s)">删除</el-button>
            </span>
          </el-tooltip>
        </div>
      </div>
      <div class="card add" @click="openEdit()">
        <el-icon :size="26"><Plus /></el-icon>
        <span>添加订阅</span>
      </div>
    </div>

    <el-dialog v-model="edit.visible" :title="edit.id ? `编辑订阅：${edit.origName}` : '添加订阅'" width="640px" :close-on-click-modal="false">
      <el-form label-width="96px">
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" maxlength="24" placeholder="例如 机场A" />
        </el-form-item>
        <el-form-item label="订阅地址" required>
          <div class="url-row">
            <el-input v-model="edit.urlInput" :placeholder="edit.id && !edit.revealed ? `${maskUrl(edit.origUrl)}（不修改请留空）` : 'https://...'" class="mono" clearable @input="onUrlInput" />
            <el-button v-if="edit.id && !edit.revealed" @click="reveal">显示</el-button>
          </div>
          <div class="demo-urls muted">
            演示地址：
            <el-link v-for="d in DEMO_URLS" :key="d.url" type="primary" :underline="false" @click="useDemo(d.url)">{{ d.label }}</el-link>
          </div>
        </el-form-item>
        <el-form-item label="节点过滤">
          <el-input v-model="edit.form.filter" class="mono" placeholder="可选，节点名正则；只保留匹配的节点，例如 香港|日本" clearable @input="probeStale = true" />
        </el-form-item>
        <el-form-item label="更新间隔">
          <el-select v-model="edit.form.interval" style="width: 160px">
            <el-option v-for="o in INTERVALS" :key="o.v" :label="o.l" :value="o.v" />
          </el-select>
        </el-form-item>
        <el-form-item label="经分组拉取">
          <TargetSelect v-model="edit.form.viaGroup" groups-only clearable placeholder="不设置则直连拉取" />
          <div class="muted tip">订阅地址直连不通时使用；预检会经内核代理端口请求，应用后由内核严格经该分组拉取</div>
        </el-form-item>
      </el-form>

      <div class="probe">
        <div class="probe-head">
          <span class="card-title" style="margin: 0">预检</span>
          <span class="muted tip">{{ needProbe ? '地址有变化，需要预检通过才能保存' : '地址未修改，无需预检' }}</span>
          <div class="spacer" />
          <el-button :loading="probing" :disabled="!effectiveUrl" @click="doProbe">测试</el-button>
        </div>
        <template v-if="probeRes">
          <el-alert v-if="!probeRes.ok" type="error" :title="probeRes.reason" :closable="false" show-icon />
          <template v-else>
            <el-alert type="success" :closable="false" show-icon :title="`解析成功：${probeRes.nodes.length} 个节点${edit.form.filter ? `，过滤后保留 ${probeRes.filteredCount} 个` : ''}`" />
            <div class="tag-row protos">
              <el-tag v-for="(n, p) in probeRes.protocols" :key="p" size="small" effect="plain">{{ p }} × {{ n }}</el-tag>
            </div>
            <div class="nodes">
              <span v-for="n in probeRes.nodes" :key="n.name" class="node" :class="{ excluded: !kept(n.name) }">{{ n.name }}</span>
            </div>
          </template>
          <div v-if="probeStale" class="muted tip">地址或过滤条件已变化，请重新测试</div>
        </template>
      </div>

      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!canSave" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh } from '@element-plus/icons-vue'
import * as api from '../api'
import { errorFor, handleError, refresh, save, store } from '../stores/config'
import type { ProbeResult, Subscription } from '../types'
import { fmtAgo, fmtBytes, fmtInterval } from '../utils'
import TargetTag from '../components/TargetTag.vue'
import TargetSelect from '../components/TargetSelect.vue'

const { maskUrl } = api
const INTERVALS = [
  { v: 1800, l: '30 分钟' },
  { v: 3600, l: '1 小时' },
  { v: 21600, l: '6 小时' },
  { v: 43200, l: '12 小时' },
  { v: 86400, l: '1 天' },
]
const DEMO_URLS = [
  { label: '正常订阅', url: 'https://sub.newair.example/api/v1/client/subscribe?token=5e8a2b91c0d4' },
  { label: '返回 404', url: 'https://sub.dead.example/404/token=deadbeef' },
  { label: '返回网页', url: 'https://sub.html.example/login' },
  { label: '直连不通', url: 'https://sub.blocked.example/link/aa11bb22' },
]

const subs = computed(() => store.working.subscriptions)
const applied = computed(() => (store.appliedRevisionId, api.getApplied()))
const tick = ref(0)
const info = (s: Subscription) => (tick.value, store.appliedRevisionId, api.providerInfo(s.id))
const isNew = (s: Subscription) => !applied.value.subscriptions.some((x) => x.id === s.id)
const urlChanged = (s: Subscription) => applied.value.subscriptions.find((x) => x.id === s.id)?.url !== s.url
const nodeCount = (s: Subscription) => (tick.value, store.version, store.appliedRevisionId, api.previewSubscriptionNodes(s.id).length)
const used = (s: Subscription) => (info(s)?.userinfo?.upload ?? 0) + (info(s)?.userinfo?.download ?? 0)
const usedPct = (s: Subscription) => Math.min(100, Math.round((used(s) / (info(s)?.userinfo?.total || 1)) * 100))
const expire = (s: Subscription) => {
  const e = info(s)?.userinfo?.expire
  if (!e) return '—'
  const days = Math.ceil((e * 1000 - Date.now()) / 86400_000)
  return `${new Date(e * 1000).toLocaleDateString()}（${days} 天）`
}
const usedBy = (s: Subscription) => store.working.groups.filter((g) => g.providers.includes(s.id)).map((g) => `「${g.name}」`)

const refreshing = ref('')
async function doRefresh(s: Subscription) {
  refreshing.value = s.id
  const r = await api.refreshSubscription(s.id)
  refreshing.value = ''
  tick.value++
  ElMessage({ type: r.ok ? 'success' : 'warning', message: `「${s.name}」${r.message}` })
}
async function toggle(s: Subscription) {
  await save((v) => api.saveSubscription(v, { ...s, enabled: !s.enabled }), s.enabled ? '已停用' : '已启用')
}
async function remove(s: Subscription) {
  await ElMessageBox.confirm(`删除订阅「${s.name}」？应用后会同时删除它的节点缓存文件。`, '删除订阅', { type: 'warning', confirmButtonText: '删除' })
  await save((v) => api.deleteSubscription(v, s.id), '已删除')
}

// ---- 编辑 ----
const blank = (): Subscription => ({ id: '', name: '', url: '', interval: 3600, filter: '', enabled: true })
const edit = reactive({ visible: false, id: '', origName: '', origUrl: '', urlInput: '', revealed: false, form: blank() })
const probeRes = ref<ProbeResult | null>(null)
const probing = ref(false)
const probeStale = ref(false)
const probedUrl = ref('')

function openEdit(s?: Subscription) {
  edit.form = s ? { ...blank(), ...s } : blank()
  edit.id = s?.id ?? ''
  edit.origName = s?.name ?? ''
  edit.origUrl = s?.url ?? ''
  edit.urlInput = ''
  edit.revealed = !s
  probeRes.value = null
  probeStale.value = false
  probedUrl.value = ''
  edit.visible = true
}
function reveal() {
  edit.urlInput = edit.origUrl
  edit.revealed = true
}
function useDemo(url: string) {
  edit.urlInput = url
  edit.revealed = true
  onUrlInput()
}
function onUrlInput() {
  probeStale.value = true
}
const effectiveUrl = computed(() => edit.urlInput.trim() || edit.origUrl)
const needProbe = computed(() => effectiveUrl.value !== edit.origUrl)
const kept = (name: string) => {
  if (!edit.form.filter) return true
  try {
    return new RegExp(edit.form.filter).test(name)
  } catch {
    return true
  }
}
const canSave = computed(() => {
  if (!edit.form.name.trim() || !effectiveUrl.value) return false
  if (needProbe.value) return !!probeRes.value?.ok && !probeStale.value && probedUrl.value === effectiveUrl.value
  return true
})

async function doProbe() {
  probing.value = true
  try {
    probeRes.value = await api.testSubscription(effectiveUrl.value, edit.form.filter || undefined, edit.form.viaGroup || undefined)
    probedUrl.value = effectiveUrl.value
    probeStale.value = false
  } catch (e) {
    handleError(e)
  } finally {
    probing.value = false
  }
}

async function submit() {
  const sub: Subscription = { ...edit.form, id: edit.id, name: edit.form.name.trim(), url: effectiveUrl.value, filter: edit.form.filter || undefined, viaGroup: edit.form.viaGroup || undefined }
  const r = await save((v) => api.saveSubscription(v, sub), needProbe.value ? '已保存，预检内容会在应用时写入节点缓存' : '已保存')
  if (r !== undefined) {
    edit.visible = false
    refresh()
  }
}
</script>

<style scoped>
.scard {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.scard.err {
  border-color: var(--el-color-danger);
}
.scard.off {
  opacity: 0.65;
}
.shead {
  display: flex;
  align-items: center;
  gap: 8px;
}
.shead .spacer {
  flex: 1;
}
.sname {
  font-weight: 600;
  font-size: 15px;
}
.url {
  color: var(--muted);
  word-break: break-all;
}
.serr {
  color: var(--el-color-danger);
  font-size: 12.5px;
}
.stats {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 8px;
  text-align: center;
  padding: 10px 0;
  border-top: 1px dashed var(--border);
  border-bottom: 1px dashed var(--border);
}
.num {
  font-size: 20px;
  font-weight: 600;
}
.num.small {
  font-size: 14px;
  line-height: 28px;
}
.lbl {
  font-size: 12px;
}
.usage {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  margin-top: -6px;
}
.kv.small {
  font-size: 12.5px;
}
.actions {
  display: flex;
  gap: 8px;
  margin-top: auto;
}
.add {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--muted);
  border-style: dashed;
  cursor: pointer;
  min-height: 200px;
}
.add:hover {
  color: var(--el-color-primary);
  border-color: var(--el-color-primary);
}
.url-row {
  display: flex;
  gap: 8px;
  width: 100%;
}
.demo-urls {
  font-size: 12px;
  display: flex;
  gap: 10px;
  margin-top: 4px;
  flex-wrap: wrap;
}
.tip {
  font-size: 12px;
  line-height: 1.5;
}
.probe {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.probe-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.probe-head .spacer {
  flex: 1;
}
.nodes {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  max-height: 120px;
  overflow-y: auto;
  font-size: 12.5px;
}
.node.excluded {
  color: var(--muted);
  text-decoration: line-through;
}
</style>
