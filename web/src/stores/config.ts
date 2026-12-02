import { reactive } from 'vue'
import { ElMessage } from 'element-plus'
import * as api from '../api'
import type { ApplyNotice } from '../api'
import type { ApplyStep, DiffItem, Snapshot, ValidationError } from '../types'

export const APPLY_STEPS: { key: ApplyStep; label: string }[] = [
  { key: 'render', label: '渲染配置' },
  { key: 'validate', label: '内核校验（mihomo -t）' },
  { key: 'write-cache', label: '写入订阅缓存' },
  { key: 'write', label: '替换配置文件' },
  { key: 'reload', label: '热加载（PUT /configs）' },
  { key: 'record', label: '记录版本' },
]

export const store = reactive({
  working: api.getWorking() as Snapshot,
  version: 0,
  appliedRevisionId: 0,
  autoApply: false,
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
  kernel: api.getKernel(),
})

export function refresh() {
  const st = api.getState()
  store.working = api.getWorking()
  store.version = st.workingVersion
  store.appliedRevisionId = st.appliedRevisionId
  store.autoApply = st.autoApply
  store.pending = st.pending
  store.kernel = api.getKernel()
}

refresh()

window.addEventListener('storage', (e) => {
  if (e.key?.startsWith('junction-demo')) refresh()
})

let autoTimer: number | undefined

/** 执行一次写操作：处理 409 / 422，成功后刷新并按需自动应用 */
export async function save<T>(fn: (version: number) => Promise<T>, okMsg = '已保存'): Promise<T | undefined> {
  try {
    const r = await fn(store.version)
    refresh()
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
  Object.assign(a, { visible: true, running: true, step: null, title: `回滚到 #${id}`, ok: null, errors: [], notices: [], revisionId: 0 })
  try {
    finishApply(await api.restoreRevision(id, (s) => (a.step = s)))
  } catch (e) {
    a.running = false
    a.visible = false
    handleError(e)
  }
}

function finishApply(res: api.ApplyResult) {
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
  refresh()
  if (res.ok && !res.notices.length) {
    window.setTimeout(() => {
      if (store.apply.ok && !store.apply.running) store.apply.visible = false
    }, 1200)
  }
}

export async function discardAll() {
  await api.discard()
  store.errors = []
  refresh()
  ElMessage.success('已丢弃未应用的修改')
}

export function setAutoApply(on: boolean) {
  api.setAutoApply(on)
  refresh()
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
