<template>
  <div class="page">
    <div class="page-head">
      <h2>订阅</h2>
      <span class="desc">{{ store.kernel.caps.providers ? '节点由内核按更新间隔自动拉取，更新时不重启内核' : '当前内核 sing-box 没有订阅 provider：由管理服务按间隔拉取，节点有变化时在空闲时段重载内核' }}；修改地址前会先预检，没有订阅地址时也可以手动填写节点</span>
      <div class="spacer" />
      <el-button type="primary" :icon="Plus" @click="openEdit()">添加订阅</el-button>
    </div>

    <el-alert v-if="kernelError" type="warning" :closable="false" show-icon :title="kernelError" style="margin-bottom: 12px" />
    <div class="grid-cards">
      <div v-for="s in subs" :key="s.id" class="card scard" :class="{ err: errorFor('subscription', s.id), off: !s.enabled }">
        <div class="shead">
          <span class="sname">{{ s.name }}</span>
          <el-tag v-if="!s.enabled" size="small" type="info">已停用</el-tag>
          <el-tag v-if="isNew(s)" size="small" type="warning">新增，待应用</el-tag>
          <el-tag v-else-if="urlChanged(s)" size="small" type="warning">地址已修改，待应用</el-tag>
          <el-tag v-else-if="contentChanged(s)" size="small" type="warning">节点已修改，待应用</el-tag>
          <div class="spacer" />
          <el-switch :model-value="s.enabled" size="small" @change="toggle(s)" />
        </div>
        <div v-if="s.kind === 'manual'" class="url">手动填写的节点</div>
        <div v-else class="url mono" :title="'点「编辑」可查看完整地址'">{{ s.url }}</div>
        <div v-if="errorFor('subscription', s.id)" class="serr">{{ errorFor('subscription', s.id) }}</div>

        <div class="stats">
          <div>
            <div class="num">{{ nodeCount(s) }}</div>
            <div class="muted lbl">节点<span v-if="s.filter">（已过滤）</span></div>
          </div>
          <div>
            <div class="num">{{ s.kind === 'manual' ? '—' : fmtInterval(s.interval) }}</div>
            <div class="muted lbl">更新间隔</div>
          </div>
          <div>
            <div class="num small">{{ fmtAgo(info(s)?.updatedAt ?? 0) }}</div>
            <div class="muted lbl">上次更新</div>
          </div>
        </div>

        <template v-if="info(s)?.total">
          <el-progress :percentage="usedPct(s)" :stroke-width="8" :show-text="false" :status="usedPct(s) > 85 ? 'exception' : undefined" />
          <div class="usage muted">
            <span>已用 {{ fmtBytes(used(s)) }} / {{ fmtBytes(info(s)!.total) }}</span>
            <span>到期 {{ expire(s) }}</span>
          </div>
        </template>

        <div class="kv small">
          <template v-if="s.filter">
            <span>filter</span>
            <span class="mono">{{ s.filter }}</span>
          </template>
          <template v-if="s.dialerGroup">
            <span>前置代理</span>
            <span class="chain">
              <TargetTag :id="s.dialerGroup" />
              <template v-if="groupExists(s.dialerGroup)"><span class="muted">→ 本订阅节点 → 目标</span></template>
            </span>
          </template>
          <template v-if="s.viaGroup">
            <span>拉取订阅时经过</span>
            <TargetTag :id="s.viaGroup" />
          </template>
          <template v-if="usedBy(s).length">
            <span>被引用</span>
            <span class="muted">{{ usedBy(s).join('、') }}</span>
          </template>
        </div>

        <div class="actions">
          <el-tooltip :disabled="s.kind !== 'manual'" content="手动订阅没有地址，修改节点后应用即可生效">
            <span>
              <el-button size="small" :icon="Refresh" :loading="refreshing === s.id" :disabled="isNew(s) || !s.enabled || s.kind === 'manual'" @click="doRefresh(s)">立即更新</el-button>
            </span>
          </el-tooltip>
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
      <el-form label-width="112px">
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" maxlength="24" placeholder="例如 机场A" />
        </el-form-item>
        <el-form-item label="来源">
          <el-radio-group v-model="edit.kind" @change="onKindChange">
            <el-radio-button value="remote">订阅地址</el-radio-button>
            <el-radio-button value="manual">手动填写</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="manual" label="节点" required>
          <div class="content-box">
            <el-input
              v-model="edit.contentInput"
              type="textarea"
              :rows="7"
              class="mono"
              :placeholder="hasSavedContent && !edit.contentRevealed ? '已保存的节点不显示（不修改请留空）' : CONTENT_HINT"
              @input="probeStale = true"
            />
            <el-button v-if="hasSavedContent && !edit.contentRevealed" @click="reveal">显示</el-button>
          </div>
          <div class="muted tip">一行一个分享链接（ss、vmess、trojan、vless、hysteria2、tuic、socks5、http 等），或带 proxies: 的 Clash 配置。节点等同账号凭据，保存后页面上不再显示</div>
        </el-form-item>
        <el-form-item v-if="!manual" label="订阅地址" required>
          <div class="url-row">
            <el-input v-model="edit.urlInput" :placeholder="hasSavedUrl && !edit.revealed ? `${edit.origUrl}（不修改请留空）` : 'https://...'" class="mono" clearable @input="onUrlInput" />
            <el-button v-if="hasSavedUrl && !edit.revealed" @click="reveal">显示</el-button>
          </div>
        </el-form-item>
        <el-form-item label="节点过滤">
          <el-input v-model="edit.form.filter" class="mono" placeholder="可选，节点名正则；只保留匹配的节点，例如 香港|日本" clearable @input="probeStale = true" />
        </el-form-item>
        <el-form-item v-if="!manual" label="更新间隔">
          <el-select v-model="edit.form.interval" style="width: 160px">
            <el-option v-for="o in INTERVALS" :key="o.v" :label="o.l" :value="o.v" />
          </el-select>
        </el-form-item>
        <el-form-item label="前置代理">
          <TargetSelect v-model="edit.form.dialerGroup" groups-only clearable :disabled-reason="loopReason" placeholder="不设置则直接连接节点" />
          <div class="muted tip">这个订阅的所有节点会先经所选分组再连出去，用于落地机、中转</div>
        </el-form-item>
        <el-form-item v-if="!manual" label="拉取订阅时经过">
          <TargetSelect v-model="edit.form.viaGroup" groups-only clearable placeholder="不设置则直连拉取" />
          <div class="muted tip">订阅地址直连不通时使用；预检会经内核代理端口请求，应用后由内核严格经该分组拉取</div>
        </el-form-item>
      </el-form>

      <div class="probe">
        <div class="probe-head">
          <span class="card-title" style="margin: 0">{{ manual ? '解析' : '预检' }}</span>
          <span class="muted tip">{{ manual ? '只解析节点、不联网；保存时会再检查一遍' : needProbe ? '地址有变化，需要预检通过才能保存' : '地址未修改，无需预检' }}</span>
          <div class="spacer" />
          <el-button :loading="probing" :disabled="manual ? !contentInput && !hasSavedContent : !hasSavedUrl && !urlInput" @click="doProbe">测试</el-button>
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
          <div v-if="probeStale" class="muted tip">{{ manual ? '节点' : '地址' }}或过滤条件已变化，请重新测试</div>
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
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { errorFor, handleError, save, store } from '../stores/config'
import type { ProbeResult, Subscription } from '../types'
import { fmtAgo, fmtBytes, fmtInterval } from '../utils'
import TargetTag from '../components/TargetTag.vue'
import TargetSelect from '../components/TargetSelect.vue'

const INTERVALS = [
  { v: 1800, l: '30 分钟' },
  { v: 3600, l: '1 小时' },
  { v: 21600, l: '6 小时' },
  { v: 43200, l: '12 小时' },
  { v: 86400, l: '1 天' },
]

const subs = computed(() => store.working.subscriptions)
const status = ref<Record<string, api.SubscriptionStatus>>({})
const kernelError = ref('')
async function loadStatus() {
  try {
    const r = await api.subscriptionStatus()
    status.value = r.subscriptions
    kernelError.value = r.kernelError
  } catch (e) {
    handleError(e)
  }
}
onMounted(loadStatus)
watch(() => [store.version, store.appliedRevisionId], loadStatus)

const info = (s: Subscription) => status.value[s.id]?.kernel
const isNew = (s: Subscription) => status.value[s.id]?.pending === 'new'
const urlChanged = (s: Subscription) => status.value[s.id]?.pending === 'url'
const contentChanged = (s: Subscription) => status.value[s.id]?.pending === 'content'
// 待应用时显示预检的节点数，否则显示内核里的
const nodeCount = (s: Subscription) => status.value[s.id]?.staged?.filteredCount ?? info(s)?.nodes ?? 0
const used = (s: Subscription) => (info(s)?.upload ?? 0) + (info(s)?.download ?? 0)
const usedPct = (s: Subscription) => Math.min(100, Math.round((used(s) / (info(s)?.total || 1)) * 100))
const expire = (s: Subscription) => {
  const e = info(s)?.expire
  if (!e) return '—'
  const days = Math.ceil((e * 1000 - Date.now()) / 86400_000)
  return `${new Date(e * 1000).toLocaleDateString()}（${days} 天）`
}
const usedBy = (s: Subscription) => store.working.groups.filter((g) => g.providers.includes(s.id)).map((g) => `「${g.name}」`)

const refreshing = ref('')
async function doRefresh(s: Subscription) {
  refreshing.value = s.id
  try {
    const r = await api.refreshSubscription(s.id)
    ElMessage({ type: r.ok ? 'success' : 'warning', message: `「${s.name}」${r.message}` })
    await loadStatus()
  } catch (e) {
    handleError(e)
  } finally {
    refreshing.value = ''
  }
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
const CONTENT_HINT = 'socks5://用户名:密码@1.2.3.4:1080#家里\nhttp://1.2.3.4:8080#公司\nss://...#香港'
// origUrl 是打码后的地址；urlInput 为空表示不修改地址。contentInput 为空且原来就是手动订阅时表示不修改节点
const edit = reactive({
  visible: false,
  id: '',
  origName: '',
  origUrl: '',
  urlInput: '',
  revealed: false,
  kind: 'remote' as 'remote' | 'manual',
  origKind: 'remote' as 'remote' | 'manual',
  contentInput: '',
  contentRevealed: false,
  form: blank(),
})
const manual = computed(() => edit.kind === 'manual')
const hasSavedContent = computed(() => !!edit.id && edit.origKind === 'manual')
const hasSavedUrl = computed(() => !!edit.id && edit.origKind === 'remote')
const contentInput = computed(() => edit.contentInput.trim())
function onKindChange() {
  probeRes.value = null
  probeStale.value = false
}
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
  edit.kind = edit.origKind = s?.kind === 'manual' ? 'manual' : 'remote'
  edit.contentInput = ''
  edit.contentRevealed = false
  probeRes.value = null
  probeStale.value = false
  probedUrl.value = ''
  edit.visible = true
}
async function reveal() {
  const what = manual.value ? '节点' : '订阅地址'
  try {
    await ElMessageBox.confirm(`${what}等同账号凭据，泄露后别人可以使用你的流量。确定在页面上显示完整${what}？`, `显示${what}`, { type: 'warning', confirmButtonText: '显示' })
  } catch {
    return
  }
  try {
    const r = await api.revealSubscription(edit.id)
    if (manual.value) {
      edit.contentInput = r.content
      edit.contentRevealed = true
    } else {
      edit.origUrl = r.url
      edit.urlInput = r.url
      edit.revealed = true
    }
  } catch (e) {
    handleError(e)
  }
}
function onUrlInput() {
  probeStale.value = true
}
const urlInput = computed(() => edit.urlInput.trim())
const needProbe = computed(() => !manual.value && (!hasSavedUrl.value || (!!urlInput.value && urlInput.value !== edit.origUrl)))
const kept = (name: string) => {
  if (!edit.form.filter) return true
  try {
    return new RegExp(edit.form.filter).test(name)
  } catch {
    return true
  }
}
const canSave = computed(() => {
  if (!edit.form.name.trim()) return false
  // 手动订阅保存时由服务端解析检查，不要求先测试
  if (manual.value) return !!contentInput.value || hasSavedContent.value
  if (!hasSavedUrl.value && !urlInput.value) return false
  if (needProbe.value) return !!probeRes.value?.ok && !probeStale.value && probedUrl.value === urlInput.value
  return true
})

async function doProbe() {
  probing.value = true
  try {
    probeRes.value = manual.value
      ? await api.testSubscription({ id: edit.id || undefined, kind: 'manual', content: contentInput.value || (hasSavedContent.value ? api.MASKED : ''), filter: edit.form.filter || undefined })
      : await api.testSubscription({ id: edit.id || undefined, url: urlInput.value || undefined, filter: edit.form.filter || undefined, viaGroup: edit.form.viaGroup || undefined })
    probedUrl.value = urlInput.value
    probeStale.value = false
  } catch (e) {
    handleError(e)
  } finally {
    probing.value = false
  }
}

const groupExists = (id: string) => store.working.groups.some((g) => g.id === id)
// 新订阅还没被任何分组引用，不会形成循环
const loopReason = (id: string) => (edit.id && api.groupUsesSub(store.working, id, edit.id) ? '包含本订阅的节点，会形成循环' : '')

async function submit() {
  const base = { ...edit.form, id: edit.id, name: edit.form.name.trim(), filter: edit.form.filter || undefined }
  const sub: Subscription = manual.value
    ? { ...base, kind: 'manual', content: contentInput.value ? edit.contentInput : api.MASKED }
    : { ...base, kind: undefined, url: urlInput.value || (hasSavedUrl.value ? edit.origUrl : ''), viaGroup: edit.form.viaGroup || undefined }
  sub.dialerGroup = edit.form.dialerGroup || undefined
  const r = await save((v) => api.saveSubscription(v, sub), manual.value ? '已保存，节点会在应用时生效' : needProbe.value ? '已保存，预检内容会在应用时写入节点缓存' : '已保存')
  if (r !== undefined) edit.visible = false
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
.chain {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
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
.content-box {
  display: flex;
  gap: 8px;
  width: 100%;
  align-items: flex-start;
}
.url-row {
  display: flex;
  gap: 8px;
  width: 100%;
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
