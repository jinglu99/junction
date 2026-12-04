<template>
  <div class="page">
    <div class="page-head">
      <h2>代理</h2>
      <el-radio-group v-model="tab" size="small">
        <el-radio-button value="groups">分组</el-radio-button>
        <el-radio-button value="providers" :disabled="!store.kernel.caps.runtime.providers">订阅</el-radio-button>
      </el-radio-group>
      <span class="desc">{{ tab === 'groups' ? '显示内核当前的选择，切换立即生效，不需要应用；要调整分组的成员请到「配置 › 分组」' : '内核里的订阅：节点、流量和到期，更新不重启内核' }}</span>
      <div class="spacer" />
      <el-checkbox v-if="tab === 'groups' && groups.some((g) => g.auto)" v-model="hideAuto" size="small">隐藏自动生成的地区分组</el-checkbox>
      <el-button v-if="tab === 'groups'" size="small" @click="expandAll(!allOpen)">{{ allOpen ? '全部收起' : '全部展开' }}</el-button>
      <el-button size="small" :icon="RefreshRight" :loading="loading" @click="load(true)">刷新</el-button>
    </div>

    <el-alert v-if="error" type="warning" :closable="false" show-icon :title="error" style="margin-bottom: 14px" />

    <template v-if="tab === 'groups'">
      <el-empty v-if="!error && !loading && !groups.length" description="内核里还没有分组：到「配置 › 分组」新增并应用">
        <el-button type="primary" plain @click="router.push('/groups')">去新增分组</el-button>
      </el-empty>
      <div v-for="g in shownGroups" :key="g.name" class="card group">
        <div class="ghead" @click="toggleOpen(g.name)">
          <el-icon class="arrow" :class="{ open: isOpen(g.name) }"><ArrowRight /></el-icon>
          <span class="gname">{{ g.name }}</span>
          <el-tag size="small" effect="plain">{{ GROUP_TYPE_LABEL[g.type] }}</el-tag>
          <el-tag v-if="g.auto" size="small" :type="g.auto === 'region' ? 'success' : 'warning'">{{ g.auto === 'region' ? '自动·地区' : '自动·兜底' }}</el-tag>
          <span class="now">
            <el-icon class="muted"><Right /></el-icon>
            <span>{{ chainOf(g).join(' → ') || '—' }}</span>
            <el-tag v-if="g.fixed" size="small" type="warning" closable @close.stop="unfix(g)">已固定</el-tag>
          </span>
          <span class="muted count hide-mobile">{{ g.options.length }} 个选项</span>
          <div class="spacer" />
          <el-tooltip :disabled="!g.fixed" content="整组测速会让内核取消固定，恢复自动选择">
            <span>
              <el-button size="small" text aria-label="测速" :loading="testing[g.name]" @click.stop="testGroup(g)">
                <el-icon><Lightning /></el-icon><span class="hide-mobile">测速</span>
              </el-button>
            </span>
          </el-tooltip>
        </div>
        <div v-if="!isOpen(g.name)" class="dots">
          <el-tooltip v-for="o in g.options" :key="o.name" :content="`${o.name}${delayOf(g, o) === undefined ? '' : ` · ${delayText(delayOf(g, o))}`}`" :show-after="300">
            <span class="dot" :class="[delayClass(delayOf(g, o)), { cur: g.now === o.name }]" />
          </el-tooltip>
        </div>
        <div v-else class="opts">
          <div v-for="o in g.options" :key="o.name" class="opt" :class="{ cur: g.now === o.name, busy: busy === `${g.name}/${o.name}` }" @click="choose(g, o.name)">
            <div class="oname">
              <span>{{ o.name }}</span>
              <el-icon v-if="g.fixed === o.name" class="pin"><Lock /></el-icon>
            </div>
            <div class="ometa">
              <span class="muted otype">{{ optionType(o) }}</span>
              <span v-if="o.kind === 'node'" class="delay mono" :class="delayClass(delayOf(g, o))" title="点击单独测速" @click.stop="testOne(o, g.testUrl)">
                <el-icon v-if="testing[o.name]" class="is-loading"><Loading /></el-icon>
                <template v-else>{{ delayText(delayOf(g, o)) }}</template>
              </span>
            </div>
          </div>
        </div>
        <div v-if="isOpen(g.name) && (g.type === 'url-test' || g.type === 'fallback')" class="muted hint">自动测速 / 故障转移分组：点节点可「固定」使用，点「已固定」上的 × 恢复自动选择</div>
        <div v-else-if="isOpen(g.name) && g.type === 'load-balance'" class="muted hint">负载均衡分组由内核在节点间分配流量，不能手动选择</div>
      </div>
    </template>

    <template v-else>
      <el-empty v-if="!subs.length" description="还没有订阅：到「配置 › 订阅」添加并应用">
        <el-button type="primary" plain @click="router.push('/subscriptions')">去添加订阅</el-button>
      </el-empty>
      <div v-else class="grid-cards">
        <div v-for="s in subs" :key="s.id" class="card prov" :class="{ off: !s.enabled }">
          <div class="phead">
            <span class="gname">{{ s.name }}</span>
            <el-tag v-if="!s.enabled" size="small" type="info">已停用</el-tag>
            <el-tag v-else-if="!kernelName(s)" size="small" type="warning">待应用</el-tag>
            <div class="spacer" />
            <span class="muted small">{{ fmtAgo(info(s)?.updatedAt ?? 0) }}更新</span>
          </div>
          <div class="kv">
            <span>节点</span>
            <span>{{ nodes(s).length || info(s)?.nodes || 0 }} 个</span>
            <template v-if="info(s)?.total">
              <span>流量</span>
              <span>{{ fmtBytes(used(s)) }} / {{ fmtBytes(info(s)!.total) }}</span>
              <span>到期</span>
              <span>{{ expire(s) }}</span>
            </template>
          </div>
          <el-progress v-if="info(s)?.total" :percentage="usedPct(s)" :stroke-width="8" :status="usedPct(s) > 85 ? 'exception' : undefined" />
          <div v-if="nodes(s).length" class="nodes">
            <el-tooltip v-for="n in nodes(s)" :key="n.name" :content="`${n.name} · ${n.type}${lastDelay(n) === undefined ? '' : ` · ${delayText(lastDelay(n))}`}`" :show-after="300">
              <span class="node mono" :class="[delayClass(lastDelay(n)), { dead: lastDelay(n) === 0 }]">{{ n.name }}</span>
            </el-tooltip>
          </div>
          <div class="pact">
            <el-tooltip :disabled="!!kernelName(s) && s.enabled" :content="!s.enabled ? '订阅已停用' : '应用后才能更新'">
              <span>
                <el-button size="small" :icon="Refresh" :loading="busy === `r${s.id}`" :disabled="!kernelName(s) || !s.enabled" @click="refreshSub(s)">立即更新</el-button>
                <el-button size="small" :icon="FirstAidKit" :loading="busy === `h${s.id}`" :disabled="!kernelName(s) || !s.enabled" @click="health(s)">健康检查</el-button>
              </span>
            </el-tooltip>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowRight, FirstAidKit, Lightning, Loading, Lock, Refresh, RefreshRight, Right } from '@element-plus/icons-vue'
import * as api from '../api/server'
import {
  getProviders,
  getProxies,
  healthcheckProvider,
  lastDelay,
  mergeProviderNodes,
  optionDelay,
  providerNodes,
  proxyGroups,
  selectProxy,
  selectionChain,
  testGroupDelay,
  testProxyDelay,
  unfixProxy,
  type KernelProxy,
  type ProxyGroupView,
  type ProxyOption,
} from '../api/kernel'
import { handleError, store } from '../stores/config'
import type { Snapshot, Subscription } from '../types'
import { delayClass, fmtAgo, fmtBytes, GROUP_TYPE_LABEL } from '../utils'

const router = useRouter()
const tab = ref<'groups' | 'providers'>('groups')
const hideAuto = ref(false)

// ---- 数据 ----
const proxies = ref<Record<string, KernelProxy>>({})
const applied = ref<Snapshot | null>(null)
const status = ref<Record<string, api.SubscriptionStatus>>({})
const error = ref('')
const loading = ref(false)
let inFlight = false
let reloadAfter = false

async function appliedOrNull(): Promise<Snapshot | null> {
  try {
    return (await api.getApplied()).snapshot
  } catch (e) {
    if (e instanceof api.ApiError && e.status === 404) return null
    throw e
  }
}

/** 读取内核里的分组、节点和订阅状态；内核暂时不可达时保留上次的数据并提示。
 *  读取期间又来了请求（例如刚切换完节点）时记下来，这次读完紧接着再读一次，保证看到的是操作之后的状态。 */
async function load(show = false) {
  if (inFlight) {
    reloadAfter = true
    return
  }
  inFlight = true
  if (show) loading.value = true
  try {
    const [p, pv, a, s] = await Promise.all([getProxies(), getProviders(), appliedOrNull(), api.subscriptionStatus()])
    proxies.value = mergeProviderNodes(p.proxies, pv.providers)
    applied.value = a
    status.value = s.subscriptions
    error.value = s.kernelError
  } catch (e) {
    error.value = e instanceof api.ApiError ? e.message : String(e)
  } finally {
    inFlight = false
    loading.value = false
    if (reloadAfter) {
      reloadAfter = false
      void load()
    }
  }
}

const groups = computed(() => proxyGroups(proxies.value, applied.value))
const shownGroups = computed(() => groups.value.filter((g) => !hideAuto.value || !g.auto))
const chainOf = (g: ProxyGroupView) => selectionChain(proxies.value, g.name)

let opened = false
const open = reactive<Record<string, boolean>>({})
watch(groups, (gs) => {
  if (opened || !gs.length) return
  opened = true
  gs.slice(0, 2).forEach((g) => (open[g.name] = true))
})
const isOpen = (name: string) => !!open[name]
const toggleOpen = (name: string) => (open[name] = !open[name])
const expandAll = (v: boolean) => shownGroups.value.forEach((g) => (open[g.name] = v))
const allOpen = computed(() => shownGroups.value.length > 0 && shownGroups.value.every((g) => open[g.name]))

const delayOf = optionDelay
const delayText = (d?: number) => (d === undefined ? '—' : d === 0 ? '超时' : `${d} ms`)
const optionType = (o: ProxyOption) => (o.kind === 'node' ? o.type : o.kind === 'group' ? GROUP_TYPE_LABEL[o.type ?? 'select'] : '内置')

// ---- 分组：切换、固定、测速 ----
const busy = ref('')
const testing = reactive<Record<string, boolean>>({})

async function choose(g: ProxyGroupView, name: string) {
  if (g.type === 'load-balance') {
    ElMessage.info('负载均衡分组不能手动选择')
    return
  }
  if (g.type === 'select' && g.now === name) return
  if (g.type !== 'select' && g.fixed === name) return
  busy.value = `${g.name}/${name}`
  try {
    await selectProxy(g.name, name)
    ElMessage.success(g.type === 'select' ? `「${g.name}」已切换到 ${name}` : `「${g.name}」已固定使用 ${name}`)
  } catch (e) {
    handleError(e)
  } finally {
    busy.value = ''
    await load()
  }
}

async function unfix(g: ProxyGroupView) {
  try {
    await unfixProxy(g.name)
    ElMessage.success(`「${g.name}」已恢复自动选择`)
  } catch (e) {
    handleError(e)
  }
  await load()
}

async function testGroup(g: ProxyGroupView) {
  testing[g.name] = true
  open[g.name] = true
  try {
    await testGroupDelay(g.name, g.testUrl)
    ElMessage.success(`「${g.name}」测速完成`)
  } catch (e) {
    if (e instanceof api.ApiError && (e.status === 504 || e.status === 503)) ElMessage.warning(`「${g.name}」里的节点都测不通：检查测速地址或节点`)
    else handleError(e)
  } finally {
    testing[g.name] = false
    await load()
  }
}

async function testOne(o: ProxyOption, url: string) {
  if (o.kind !== 'node' || !o.provider) return
  testing[o.name] = true
  try {
    if (!(await testProxyDelay(o.provider, o.name, url))) ElMessage.warning(`「${o.name}」测不通`)
  } catch (e) {
    handleError(e)
  } finally {
    testing[o.name] = false
    await load()
  }
}

// ---- 订阅 ----
const subs = computed(() => store.working.subscriptions)
const info = (s: Subscription) => status.value[s.id]?.kernel
/** 订阅在内核里的名称：以已应用的为准，改名后未应用时内核里还是旧名字。 */
const kernelName = (s: Subscription) => applied.value?.subscriptions.find((x) => x.id === s.id)?.name ?? ''
const nodes = (s: Subscription) => providerNodes(proxies.value, kernelName(s))
const used = (s: Subscription) => (info(s)?.upload ?? 0) + (info(s)?.download ?? 0)
const usedPct = (s: Subscription) => Math.min(100, Math.round((used(s) / (info(s)?.total || 1)) * 100))
const expire = (s: Subscription) => {
  const e = info(s)?.expire
  if (!e) return '—'
  const days = Math.ceil((e * 1000 - Date.now()) / 86400_000)
  return `${new Date(e * 1000).toLocaleDateString()}（${days} 天）`
}

async function refreshSub(s: Subscription) {
  busy.value = `r${s.id}`
  try {
    const r = await api.refreshSubscription(s.id)
    ElMessage({ type: r.ok ? 'success' : 'warning', message: `「${s.name}」${r.message}` })
  } catch (e) {
    handleError(e)
  } finally {
    busy.value = ''
    await load()
  }
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** 健康检查在内核后台逐个节点测，等每个节点的测速记录都刷新了再提示完成（最多等 10 秒）。 */
async function health(s: Subscription) {
  const name = kernelName(s)
  busy.value = `h${s.id}`
  try {
    const before = new Map(nodes(s).map((n) => [n.name, n.history?.at(-1)?.time]))
    await healthcheckProvider(name)
    for (let i = 0; i < 20; i++) {
      await sleep(500)
      await load()
      const now = nodes(s)
      if (now.length === before.size && now.every((n) => n.history?.at(-1)?.time !== before.get(n.name))) break
    }
    ElMessage.success(`「${s.name}」健康检查完成`)
  } catch (e) {
    handleError(e)
  } finally {
    busy.value = ''
  }
}

let timer: number
onMounted(() => {
  load(true)
  timer = window.setInterval(() => load(), 10_000)
})
onBeforeUnmount(() => window.clearInterval(timer))
watch(() => [store.appliedRevisionId, store.version], () => load())
</script>

<style scoped>
.group {
  padding: 12px 14px;
}
.group + .group {
  margin-top: 10px;
}
.ghead {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  user-select: none;
  flex-wrap: wrap;
}
.ghead .spacer,
.phead .spacer {
  flex: 1;
}
.arrow {
  transition: transform 0.2s;
  color: var(--muted);
}
.arrow.open {
  transform: rotate(90deg);
}
.gname {
  font-weight: 600;
}
.ghead .el-tag {
  flex-shrink: 0;
}
.now {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.count,
.small {
  font-size: 12px;
}
.dots {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin: 10px 0 2px 24px;
}
.dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: currentColor;
}
.dot.cur {
  outline: 2px solid var(--el-color-primary);
  outline-offset: 1px;
}
.opts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
  gap: 8px;
  margin-top: 12px;
}
.opt {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 10px;
  cursor: pointer;
  transition: all 0.15s;
  background: var(--card-bg);
  min-width: 0;
}
.opt:hover {
  border-color: var(--el-color-primary-light-5);
}
.opt.cur {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}
.opt.busy {
  opacity: 0.6;
}
.oname {
  font-size: 13px;
  font-weight: 500;
  display: flex;
  align-items: center;
  gap: 4px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.pin {
  color: var(--el-color-warning);
}
.ometa {
  display: flex;
  justify-content: space-between;
  margin-top: 4px;
  font-size: 12px;
}
.delay {
  cursor: pointer;
}
.hint {
  font-size: 12px;
  margin-top: 8px;
}
.prov {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.prov.off {
  opacity: 0.65;
}
.phead {
  display: flex;
  align-items: center;
  gap: 8px;
}
.nodes {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  max-height: 120px;
  overflow-y: auto;
  font-size: 12px;
}
.node.dead {
  text-decoration: line-through;
}
.pact {
  display: flex;
  gap: 8px;
}
.pact .el-button + .el-button {
  margin-left: 0;
}
</style>
