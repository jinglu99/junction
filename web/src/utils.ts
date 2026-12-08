import type { AutoRestartRecord, KernelInfo, KernelUpdateEvent, KernelUpdateOutcome, KernelUpdateResult, KernelUpdateStep, KernelVersion, KernelVersions, UpdatePolicyStatus } from './api/server'

export function fmtBytes(n: number, digits = 1): string {
  if (!n) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(i === 0 ? 0 : digits)} ${u[i]}`
}

export const fmtSpeed = (n: number) => `${fmtBytes(n)}/s`

export function fmtAgo(t: number): string {
  if (!t) return '从未'
  const s = Math.max(0, Math.floor((Date.now() - t) / 1000))
  if (s < 60) return `${s} 秒前`
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`
  return `${Math.floor(s / 86400)} 天前`
}

export function fmtDuration(ms: number): string {
  const s = Math.floor(ms / 1000)
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  const h = Math.floor(s / 3600)
  if (h < 24) return `${h}h ${Math.floor((s % 3600) / 60)}m`
  return `${Math.floor(h / 24)}d ${h % 24}h`
}

export function fmtTime(t: number): string {
  const d = new Date(t)
  const p = (x: number) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

export function fmtInterval(sec: number): string {
  if (sec % 86400 === 0) return `${sec / 86400} 天`
  if (sec % 3600 === 0) return `${sec / 3600} 小时`
  if (sec % 60 === 0) return `${sec / 60} 分钟`
  return `${sec} 秒`
}

export function delayClass(d?: number): string {
  if (d === undefined) return 'delay-none'
  if (d === 0) return 'delay-timeout'
  if (d < 150) return 'delay-good'
  if (d < 300) return 'delay-mid'
  return 'delay-bad'
}

export const GROUP_TYPE_LABEL: Record<string, string> = {
  select: '手动选择',
  'url-test': '自动测速',
  fallback: '故障转移',
  'load-balance': '负载均衡',
}

const REGION_ORDER = ['香港', '台湾', '日本', '新加坡', '美国', '韩国', '英国', '德国', '法国', '加拿大', '澳大利亚']

/** 出口地区探测结果的摘要：按地区计数，常见地区排前面；例如“香港 3、日本 2，未知 1”。 */
export function probeSummary(results: { region: string }[]): string {
  const count = new Map<string, number>()
  for (const r of results) count.set(r.region, (count.get(r.region) ?? 0) + 1)
  const regions = [...count.keys()].sort((a, b) => {
    if (a === '未知') return 1
    if (b === '未知') return -1
    const ia = REGION_ORDER.indexOf(a)
    const ib = REGION_ORDER.indexOf(b)
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib) || count.get(b)! - count.get(a)!
  })
  return regions.map((r) => `${r} ${count.get(r)}`).join('、')
}

/** 一段时间的人话写法：12 秒、3 分钟、2 小时 5 分钟、1 天 3 小时。 */
export function fmtSpan(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  if (s < 60) return `${s} 秒`
  if (s < 3600) return `${Math.floor(s / 60)} 分钟`
  if (s < 86400) return `${Math.floor(s / 3600)} 小时${s % 3600 >= 60 ? ` ${Math.floor((s % 3600) / 60)} 分钟` : ''}`
  return `${Math.floor(s / 86400)} 天${s % 86400 >= 3600 ? ` ${Math.floor((s % 86400) / 3600)} 小时` : ''}`
}

export interface KernelAlert {
  title: string
  detail: string
  /** 重启内核有没有可能解决问题（正在启动时不用重启） */
  restartable: boolean
}

/** 内核没有响应时给用户看的说明：能读到内核服务的状态时，分清“进程在运行但不响应”“正在启动”和“没有运行”。内核正常时返回 null。 */
export function kernelAlert(k: Pick<KernelInfo, 'running' | 'since' | 'service' | 'controlled'>, now = Date.now()): KernelAlert | null {
  if (k.running) return null
  const lasted = `已持续 ${fmtSpan(now - k.since)}`
  const state = k.service?.activeState
  if (state === 'activating' || state === 'reloading') {
    return { title: '内核正在启动', detail: `内核服务正在启动（${lasted}），稍等片刻会恢复。`, restartable: false }
  }
  if (state === 'active') {
    return {
      title: '内核没有响应',
      detail: `内核进程在运行，但管理服务连不上它的 API（${lasted}）。重启内核可以恢复，重启时所有连接会断开。`,
      restartable: true,
    }
  }
  if (state) {
    const restarts = k.service?.restarts ? `，已被自动拉起 ${k.service.restarts} 次` : ''
    return {
      title: '内核没有运行',
      detail: `内核服务的状态是 ${state}${restarts}（${lasted}）。查看内核日志找原因（native：journalctl -u junction-kernel；docker：docker logs 容器名），或重启内核。`,
      restartable: true,
    }
  }
  if (!k.controlled) {
    return {
      title: '连不上内核',
      detail: `管理服务连不上内核 API（${lasted}），这个环境没有监管内核的服务。请在服务器上重启内核。`,
      restartable: false,
    }
  }
  return {
    title: '连不上内核',
    detail: `管理服务连不上内核 API（${lasted}）。内核可能没有运行，或者还在启动；在这里重启可以恢复，重启时所有连接会断开。`,
    restartable: true,
  }
}

/** 内核版本卡片的一行摘要，例如“正在运行 v1.19.34 · 已安装 v1.19.34（当前）、v1.19.33”。 */
export function kernelVersionsSummary(info: Pick<KernelVersions, 'running' | 'installed'>): string {
  const installed = info.installed.map((i) => i.version + (i.current ? '（当前）' : '')).join('、')
  return `正在运行 ${info.running || '—'} · 已安装 ${installed || '还没有安装的版本'}`
}

/** 比正在运行的版本新的最新稳定版；没有时为空。预发布版不算。 */
export function newestKernelVersion(info: Pick<KernelVersions, 'available'>): string {
  return info.available.find((v) => v.newer && !v.prerelease)?.tag ?? ''
}

/** GitHub 的发布说明是 Markdown，页面上不渲染 Markdown，只把它整理成可读的纯文本：去掉标题井号和加粗星号，
 *  列表项换成圆点，链接留下文字和地址，图片去掉。 */
export function releaseNotesText(md: string): string {
  return md
    .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
    .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, '$1（$2）')
    .replace(/^#{1,6}[ \t]+/gm, '')
    .replace(/^[ \t]*[-*+][ \t]+/gm, '• ')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/** 版本列表上一行能做的事：没装的“更新到”这个版本，装过的“切回”；正在用的、装不了的什么都不做。 */
export function kernelVersionAction(v: Pick<KernelVersion, 'tag' | 'installed' | 'installable'>, active: string): 'update' | 'switch' | '' {
  if (v.tag === active || !v.installable) return ''
  return v.installed ? 'switch' : 'update'
}

export const KERNEL_UPDATE_STEP: Record<KernelUpdateStep, string> = {
  update: '下载、校验并安装',
  restart: '重启内核',
  health: '健康检查',
  rollback: '切回原来的版本',
}

export const KERNEL_UPDATE_RESULT: Record<KernelUpdateResult, { text: string; type: 'success' | 'warning' | 'danger' | 'info' }> = {
  updated: { text: '已更新', type: 'success' },
  installed: { text: '已安装', type: 'info' },
  rolled_back: { text: '已自动切回', type: 'warning' },
  failed: { text: '失败', type: 'danger' },
}

export interface KernelUpdateStepItem {
  step: KernelUpdateStep
  status: 'running' | 'done' | 'failed'
  detail: string
}

/** 把一条进度事件并进步骤列表：开始的步骤追加一行，结束的步骤更新最近那一行同名的步骤。 */
export function mergeKernelUpdateEvent(list: KernelUpdateStepItem[], e: KernelUpdateEvent): KernelUpdateStepItem[] {
  if (!e.done) return [...list, { step: e.step, status: 'running', detail: e.detail ?? '' }]
  const i = list.map((x) => x.step).lastIndexOf(e.step)
  if (i < 0) return list
  const next = [...list]
  next[i] = { step: e.step, status: e.failed ? 'failed' : 'done', detail: e.detail || list[i].detail }
  return next
}

/** 结果到了以后，还停在“进行中”的步骤：成功就算完成，否则就是卡在这一步。 */
export function finishKernelUpdateSteps(list: KernelUpdateStepItem[], ok: boolean): KernelUpdateStepItem[] {
  return list.map((x) => (x.status === 'running' ? { ...x, status: ok ? 'done' : 'failed' } : x))
}

/** 更新结果在页面上的说法：标题说清楚发生了什么、内核现在用的是哪个版本，提示给出处理办法。 */
export function kernelUpdateSummary(o: KernelUpdateOutcome): { type: 'success' | 'warning' | 'error' | 'info'; title: string; hint: string } {
  switch (o.result) {
    case 'updated':
      return { type: 'success', title: `已切换到 ${o.to}，内核运行正常`, hint: '' }
    case 'installed':
      return { type: 'info', title: `已安装 ${o.to}`, hint: '这个内核现在没有在运行，切换到它时使用这个版本' }
    case 'rolled_back':
      return { type: 'warning', title: `${o.to} 启动后不正常，已自动切回 ${o.from}`, hint: '可以先留在原来的版本，或换一个版本再试' }
  }
  const stay = o.from ? `，仍在用 ${o.from}` : ''
  switch (o.step) {
    case 'check':
      return { type: 'error', title: `${o.to} 校验当前配置没有通过，内核没有改动${stay}`, hint: '这个版本可能不认识当前配置里的写法：可以先留在当前版本，或换一个版本试试' }
    case 'download':
      return { type: 'error', title: `下载 ${o.to} 失败，内核没有改动${stay}`, hint: 'GitHub 直连不通时会自动改走内核的代理端口；sha256 不一致说明文件不完整或被篡改，请稍后重试' }
    case 'release':
      return { type: 'error', title: `取不到 ${o.to} 的发布信息，内核没有改动${stay}`, hint: '请稍后重试，或点「检查更新」重新取版本列表' }
  }
  return { type: 'error', title: `更新没有完成${stay}`, hint: '请在服务器上查看更新服务和内核的日志' }
}

/** 自动检查的结果：什么时候查的、有没有新版本或为什么没查到。 */
export function updateCheckText(st: UpdatePolicyStatus): string {
  if (!st.checkedAt) return '还没有检查过'
  const when = fmtAgo(st.checkedAt)
  if (st.checkError) return `${when}检查失败：${st.checkError}（一小时后重试）`
  return st.latest ? `${when}检查：有新稳定版 ${st.latest}` : `${when}检查：已是最新的稳定版`
}

/** 最近一次自动重启的说明。 */
export function autoRestartText(r: AutoRestartRecord): string {
  const head = `${fmtTime(r.at)}，内核无响应 ${fmtSpan(r.downMs)}后自动重启`
  return r.ok ? head : `${head}，但${r.message ?? '重启失败'}`
}

/** 复制文字；局域网 http 不是安全上下文，没有剪贴板接口时退回选区复制 */
export async function copyText(text: string) {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      /* 退回选区复制 */
    }
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  document.body.removeChild(ta)
}
