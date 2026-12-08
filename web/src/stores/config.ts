import { reactive } from 'vue'
import { ElMessage } from 'element-plus'
import * as api from '../api/server'
import type { ApplyNotice, ApplyResult, KernelInfo } from '../api/server'
import { CAPABILITIES } from '../mock/render'
import type { ApplyStep, DiffItem, KernelName, Snapshot, ValidationError } from '../types'

export const APPLY_STEPS: { key: ApplyStep; label: string }[] = [
  { key: 'render', label: '渲染配置' },
  { key: 'validate', label: '内核校验（mihomo -t）' },
  { key: 'write-cache', label: '写入订阅缓存、下载规则集' },
  { key: 'write', label: '替换配置文件' },
  { key: 'reload', label: '热加载（PUT /configs）' },
  { key: 'record', label: '记录版本' },
]

const emptySnapshot = (): Snapshot => ({
  subscriptions: [],
  groups: [],
  ruleSets: [],
  rules: [],
  baseSettings: {
    mixedPort: 7890,
    allowLan: false,
    logLevel: 'info',
    ipv6: false,
    dns: { listen: '', mode: 'redir-host', fakeIpRange: '', fakeIpFilter: [], preventLeak: false, nameservers: [], domestic: { ruleSets: [], nameservers: [], realIp: false }, bootstrapNameservers: [] },
    tun: { enable: false, stack: 'system', autoRoute: false, autoRedirect: false, dnsHijack: [], excludeUid: [] },
    sniff: false,
  },
  rawOverrides: { mihomo: '', singbox: '' },
  nodeRegions: [],
  inbounds: [],
})

const kernelInfo = (k: KernelInfo) => ({ ...k, caps: CAPABILITIES[k.active] })

export const store = reactive({
  loaded: false,
  working: emptySnapshot(),
  version: 0,
  appliedRevisionId: 0,
  autoApply: false,
  tunSupported: true,
  desktop: false,
  pending: [] as DiffItem[],
  errors: [] as ValidationError[],
  apply: {
    visible: false,
    running: false,
    step: null as ApplyStep | null,
    title: '',
    ok: null as boolean | null,
    errors: [] as ValidationError[],
    notices: [] as ApplyNotice[],
    revisionId: 0 as number,
  },
  theme: (localStorage.getItem('junction-theme') as 'light' | 'dark' | null) ?? 'light',
  kernel: kernelInfo({ active: 'mihomo', version: '', running: false, since: 0, failures: 0, controlled: false }),
})

/** 从管理服务重新读取工作副本和状态；读取失败时提示错误。 */
export async function refresh() {
  try {
    const [st, wk, k] = await Promise.all([api.getState(), api.getWorking(), api.getKernel()])
    store.working = wk.snapshot
    store.version = wk.version
    store.appliedRevisionId = st.appliedRevisionId
    store.autoApply = st.autoApply
    store.tunSupported = st.tunSupported
    store.desktop = st.desktop
    store.pending = st.pending
    store.kernel = kernelInfo(k)
    store.loaded = true
  } catch (e) {
    handleError(e)
  }
}

let stateBusy = false

/**
 * 定时读一次状态，让状态栏跟上后台的变化（自动探测写了草稿、自动应用了新版本、其他页面改了配置）。
 * 草稿版本号没变时只更新状态栏；变了就整份重新读草稿，免得页面拿旧草稿去覆盖后台的修改。
 */
export async function refreshState() {
  if (stateBusy || !store.loaded) return
  stateBusy = true
  try {
    const st = await api.getState()
    if (st.workingVersion !== store.version) {
      await refresh()
      return
    }
    store.appliedRevisionId = st.appliedRevisionId
    store.autoApply = st.autoApply
    store.pending = st.pending
  } catch {
    // 管理服务暂时没有响应时保留上次的状态，不打扰用户
  } finally {
    stateBusy = false
  }
}

let kernelBusy = false

/** 只刷新内核的运行状态（管理服务定时探测的结论）；布局每隔几秒调一次，check 为 true 时让管理服务立刻探测一次。 */
export async function refreshKernel(check = false) {
  if (kernelBusy) return
  kernelBusy = true
  try {
    store.kernel = kernelInfo(await (check ? api.checkKernel() : api.getKernel()))
  } catch {
    // 管理服务自己没有响应时保留上次的状态，不打扰用户
  } finally {
    kernelBusy = false
  }
}

let autoTimer: number | undefined

/** 执行一次写操作：处理 409 / 422，成功后刷新并按需自动应用 */
export async function save<T>(fn: (version: number) => Promise<T>, okMsg = '已保存'): Promise<T | undefined> {
  try {
    const r = await fn(store.version)
    await refresh()
    store.errors = []
    if (store.autoApply) {
      ElMessage.success(`${okMsg}，1 秒后自动应用`)
      window.clearTimeout(autoTimer)
      autoTimer = window.setTimeout(() => runApply(), 1000)
    } else ElMessage.success(`${okMsg}（未应用）`)
    return r
  } catch (e) {
    handleError(e)
    return undefined
  }
}

export function handleError(e: unknown) {
  if (e instanceof api.ApiError) {
    if (e.status === 401) return
    if (e.status === 409) {
      ElMessage({ type: 'warning', message: e.message, duration: 5000 })
      refresh()
    } else ElMessage.error(e.message)
  } else {
    ElMessage.error(String(e))
    console.error(e)
  }
}

export async function runApply(message = '') {
  const a = store.apply
  if (a.running) return
  Object.assign(a, { visible: true, running: true, step: null, title: '正在应用配置', ok: null, errors: [], notices: [], revisionId: 0 })
  try {
    const msg = message || autoMessage(store.pending)
    const res = await api.apply(msg, (s) => (a.step = s))
    finishApply(res)
  } catch (e) {
    a.running = false
    a.visible = false
    handleError(e)
  }
}

export async function runRestore(id: number) {
  const a = store.apply
  if (a.running) return
  Object.assign(a, { visible: true, running: true, step: null, title: `回滚到 #${id}`, ok: null, errors: [], notices: [], revisionId: 0 })
  try {
    finishApply(await api.restoreRevision(store.version, id, (s) => (a.step = s)))
  } catch (e) {
    a.running = false
    a.visible = false
    handleError(e)
  }
}

async function finishApply(res: ApplyResult) {
  const a = store.apply
  a.running = false
  a.ok = res.ok
  if (res.unchanged) {
    a.visible = false
    ElMessage.info('没有需要应用的修改')
    return
  }
  a.errors = res.errors
  a.notices = res.notices
  a.revisionId = res.revision?.id ?? 0
  store.errors = res.ok ? [] : res.errors
  await refresh()
  if (res.ok && !res.notices.length) {
    window.setTimeout(() => {
      if (store.apply.ok && !store.apply.running) store.apply.visible = false
    }, 1200)
  }
}

export async function discardAll() {
  try {
    await api.discard(store.version)
    store.errors = []
    await refresh()
    ElMessage.success('已丢弃未应用的修改')
  } catch (e) {
    handleError(e)
  }
}

export async function setAutoApply(on: boolean) {
  try {
    await api.setAutoApply(on)
  } catch (e) {
    handleError(e)
  }
  await refresh()
}

export function errorFor(entity: ValidationError['entity'], id: string): string | undefined {
  return store.errors.find((e) => e.entity === entity && e.id === id)?.message
}

function autoMessage(items: DiffItem[]): string {
  if (!items.length) return '更新配置'
  const first = items[0]
  const verb = { added: '新增', removed: '删除', modified: '修改', moved: '调整' }[first.kind]
  return items.length === 1 ? `${verb}${first.label}` : `${verb}${first.label} 等 ${items.length} 处`
}

export function setTheme(t: 'light' | 'dark') {
  store.theme = t
  localStorage.setItem('junction-theme', t)
  document.documentElement.classList.toggle('dark', t === 'dark')
}
document.documentElement.classList.toggle('dark', store.theme === 'dark')
