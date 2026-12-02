/**
 * 运行时数据：经管理服务的 /kernel/* 白名单反代访问内核（mihomo 接口）。
 * 实时数据（流量、内存、连接、日志）走 WebSocket，断线后按退避自动重连。
 */
import { reactive } from 'vue'
import { request, send } from './http'

export interface Connection {
  id: string
  host: string
  port: number
  network: string
  sourceIP: string
  rule: string
  rulePayload: string
  /** 内核给出的顺序：出口在前，最外层分组在后 */
  chains: string[]
  upload: number
  download: number
  upSpeed: number
  downSpeed: number
  start: number
  closedAt?: number
  process?: string
}

export type LogLevel = 'debug' | 'info' | 'warning' | 'error'

export interface LogLine {
  id: number
  time: number
  level: LogLevel
  text: string
}

const HISTORY = 120
const MAX_CLOSED = 300
const MAX_LOGS = 1000

export const live = reactive({
  up: 0,
  down: 0,
  upTotal: 0,
  downTotal: 0,
  memory: 0,
  history: [] as { t: number; up: number; down: number }[],
  connections: [] as Connection[],
  closed: [] as Connection[],
  logs: [] as LogLine[],
  /** 实时数据通道是否连上内核 */
  online: false,
})

// ---------- 数据转换（纯函数，便于测试） ----------

export interface RawConnection {
  id: string
  metadata: { network?: string; sourceIP?: string; destinationIP?: string; destinationPort?: string | number; host?: string; sniffHost?: string; process?: string }
  upload: number
  download: number
  start: string
  chains: string[] | null
  rule: string
  rulePayload: string
}

export interface RawConnections {
  downloadTotal: number
  uploadTotal: number
  connections: RawConnection[] | null
}

/** 把内核推送的连接快照合并进当前列表：按上次的字节数算速率，消失的连接移到已关闭。 */
export function mergeConnections(prev: Connection[], msg: RawConnections, elapsedMs: number, now: number): { active: Connection[]; closed: Connection[] } {
  const old = new Map(prev.map((c) => [c.id, c]))
  const sec = elapsedMs > 0 ? elapsedMs / 1000 : 1
  const active = (msg.connections ?? []).map((r): Connection => {
    const m = r.metadata
    const p = old.get(r.id)
    old.delete(r.id)
    return {
      id: r.id,
      host: m.host || m.sniffHost || m.destinationIP || '',
      port: Number(m.destinationPort) || 0,
      network: m.network || 'tcp',
      sourceIP: m.sourceIP || '',
      rule: r.rule,
      rulePayload: r.rulePayload,
      chains: r.chains ?? [],
      upload: r.upload,
      download: r.download,
      upSpeed: p ? Math.max(0, (r.upload - p.upload) / sec) : 0,
      downSpeed: p ? Math.max(0, (r.download - p.download) / sec) : 0,
      start: Date.parse(r.start) || now,
      process: m.process || undefined,
    }
  })
  const closed = [...old.values()].map((c) => ({ ...c, upSpeed: 0, downSpeed: 0, closedAt: now }))
  return { active, closed }
}

const LEVELS: Record<string, LogLevel> = { debug: 'debug', info: 'info', warning: 'warning', warn: 'warning', error: 'error' }

export function toLogLine(raw: { type?: string; payload?: string }, id: number, now: number): LogLine {
  return { id, time: now, level: LEVELS[raw.type ?? ''] ?? 'info', text: raw.payload ?? '' }
}

// ---------- WebSocket ----------

export type SocketFactory = (url: string) => Pick<WebSocket, 'close' | 'onopen' | 'onmessage' | 'onclose'>

const defaultFactory: SocketFactory = (url) => new WebSocket(url)

export function wsURL(path: string, loc: Pick<Location, 'protocol' | 'host'> = location) {
  return `${loc.protocol === 'https:' ? 'wss' : 'ws'}://${loc.host}/kernel${path}`
}

/** 打开一个自动重连的 WebSocket（1s、2s、4s… 最长 10s），返回关闭函数。 */
export function openStream(url: string, onData: (data: string) => void, onState: (open: boolean) => void = () => {}, factory: SocketFactory = defaultFactory): () => void {
  let stopped = false
  let retry = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let ws: ReturnType<SocketFactory> | undefined
  const connect = () => {
    ws = factory(url)
    ws.onopen = () => {
      retry = 0
      onState(true)
    }
    ws.onmessage = (e) => onData(String(e.data))
    ws.onclose = () => {
      onState(false)
      if (stopped) return
      timer = setTimeout(connect, Math.min(1000 * 2 ** retry++, 10_000))
    }
  }
  connect()
  return () => {
    stopped = true
    clearTimeout(timer)
    ws?.close()
  }
}

let stops: (() => void)[] = []
let logStop: (() => void) | undefined
let logSeq = 0
let lastConnAt = 0

function pushHistory(up: number, down: number) {
  live.up = up
  live.down = down
  live.history.push({ t: Date.now(), up, down })
  if (live.history.length > HISTORY) live.history.splice(0, live.history.length - HISTORY)
}

/** 登录后启动实时数据；重复调用无效果。 */
export function startLive() {
  if (stops.length) return
  stops = [
    openStream(wsURL('/traffic'), (d) => {
      const t = JSON.parse(d) as { up: number; down: number }
      pushHistory(t.up, t.down)
    }, (open) => (live.online = open)),
    openStream(wsURL('/memory'), (d) => {
      const m = JSON.parse(d) as { inuse: number }
      if (m.inuse) live.memory = m.inuse
    }),
    openStream(wsURL('/connections?interval=1000'), (d) => {
      const msg = JSON.parse(d) as RawConnections
      const now = Date.now()
      const { active, closed } = mergeConnections(live.connections, msg, lastConnAt ? now - lastConnAt : 0, now)
      lastConnAt = now
      live.connections = active
      live.downTotal = msg.downloadTotal
      live.upTotal = msg.uploadTotal
      if (closed.length) {
        live.closed.unshift(...closed)
        if (live.closed.length > MAX_CLOSED) live.closed.length = MAX_CLOSED
      }
    }),
  ]
  setLogLevel('info')
}

export function stopLive() {
  for (const s of stops) s()
  stops = []
  logStop?.()
  logStop = undefined
}

/** 日志通道按级别订阅（内核按级别过滤），切换级别时重连。 */
export function setLogLevel(level: LogLevel) {
  logStop?.()
  logStop = openStream(wsURL(`/logs?level=${level}`), (d) => {
    live.logs.push(toLogLine(JSON.parse(d), ++logSeq, Date.now()))
    if (live.logs.length > MAX_LOGS) live.logs.splice(0, live.logs.length - MAX_LOGS)
  })
}

// ---------- REST ----------

export interface KernelConfigs {
  mode: 'rule' | 'global' | 'direct'
  'log-level': string
  'mixed-port': number
  tun?: { enable: boolean; stack?: string; 'auto-redirect'?: boolean }
}

export const getConfigs = () => request<KernelConfigs>('GET', '/kernel/configs')

export interface KernelProxy {
  name: string
  type: string
  now?: string
  all?: string[]
  fixed?: string
  history?: { time: string; delay: number }[]
}

export const getProxies = () => request<{ proxies: Record<string, KernelProxy> }>('GET', '/kernel/proxies')

export async function closeConnection(id: string) {
  await send('DELETE', `/kernel/connections/${encodeURIComponent(id)}`)
}

export async function closeAllConnections() {
  await send('DELETE', '/kernel/connections')
}
