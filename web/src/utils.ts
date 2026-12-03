import type { KernelInfo } from './api/server'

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
      detail: `内核服务的状态是 ${state}${restarts}（${lasted}）。在服务器上执行 journalctl -u junction-kernel 查看原因，或重启内核。`,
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
