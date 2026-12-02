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

/** 内置 zashboard 的地址：后端预填为本站 /kernel 反代（由管理服务注入 secret），并隐藏升级内核和 TUN 开关。 */
export function zashboardUrl(loc: Pick<Location, 'hostname' | 'port' | 'protocol'> = location): string {
  const port = loc.port || (loc.protocol === 'https:' ? '443' : '80')
  const q = new URLSearchParams({ hostname: loc.hostname, port, secondaryPath: '/kernel', disableUpgradeCore: '1', disableTunMode: '1', label: 'Junction' })
  return `/ui/#/setup?${q}`
}
