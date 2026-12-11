/**
 * 运行时数据：经管理服务的 /kernel/* 白名单反代访问内核（mihomo 接口）。
 * 实时数据（流量、内存、连接、日志）走 WebSocket，断线后按退避自动重连。
 */
import { reactive } from 'vue'
import { BUILTINS, type Group, type GroupType, type Snapshot } from '../types'
import { ApiError, request, send } from './http'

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

let started = false
let liveFactory: SocketFactory = defaultFactory

function openLive() {
  if (stops.length) return
  stops = [
    openStream(wsURL('/traffic'), (d) => {
      const t = JSON.parse(d) as { up: number; down: number }
      pushHistory(t.up, t.down)
    }, (open) => (live.online = open), liveFactory),
    openStream(wsURL('/memory'), (d) => {
      const m = JSON.parse(d) as { inuse: number }
      if (m.inuse) live.memory = m.inuse
    }, undefined, liveFactory),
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
    }, undefined, liveFactory),
  ]
}

function closeLive() {
  for (const s of stops) s()
  stops = []
}

// 页面不可见时 WebView 会暂停 JS，但内核照常每秒推送，切回来会把攒下的帧逐帧回放；所以不可见时断开，可见时重连
function onVisibility() {
  if (document.hidden) closeLive()
  else openLive()
}

/** 登录后启动实时数据；重复调用无效果。页面不可见期间不接收流量、内存、连接。 */
export function startLive(factory: SocketFactory = defaultFactory) {
  if (started) return
  started = true
  liveFactory = factory
  document.addEventListener('visibilitychange', onVisibility)
  if (!document.hidden) openLive()
  setLogLevel('info')
}

export function stopLive() {
  started = false
  document.removeEventListener('visibilitychange', onVisibility)
  closeLive()
  logStop?.()
  logStop = undefined
}

/** 日志通道按级别订阅（内核按级别过滤），切换级别时重连。 */
export function setLogLevel(level: LogLevel) {
  logStop?.()
  logStop = openStream(wsURL(`/logs?level=${level}`), (d) => {
    live.logs.push(toLogLine(JSON.parse(d), ++logSeq, Date.now()))
    if (live.logs.length > MAX_LOGS) live.logs.splice(0, live.logs.length - MAX_LOGS)
  }, undefined, liveFactory)
}

// ---------- REST ----------

export interface KernelConfigs {
  mode: 'rule' | 'global' | 'direct'
  'log-level': string
  'mixed-port': number
  tun?: { enable: boolean; stack?: string; 'auto-redirect'?: boolean }
}

export const getConfigs = () => request<KernelConfigs>('GET', '/kernel/configs')

export type KernelMode = KernelConfigs['mode']
export const MODE_LABEL: Record<KernelMode, string> = { rule: '规则', global: '全局', direct: '直连' }

/** 临时改运行模式或日志级别：立即生效，但不写回配置，内核重启后恢复为配置里的值（配置里固定是规则模式）。 */
export const patchConfigs = (body: { mode?: KernelMode; 'log-level'?: string }) => send('PATCH', '/kernel/configs', body)
export const updateGeo = () => send('POST', '/kernel/configs/geo')
export const flushFakeIP = () => send('POST', '/kernel/cache/fakeip/flush')
export const flushDNS = () => send('POST', '/kernel/cache/dns/flush')

export interface DNSRecord {
  name: string
  type: number
  TTL: number
  data: string
}

export interface DNSResponse {
  /** DNS 状态码：0 成功，3 域名不存在 */
  Status: number
  Answer?: DNSRecord[]
}

/** 经内核的解析器查询（和内核自己解析用的是同一套上游和 hosts）。 */
export const dnsQuery = (name: string, type: string) =>
  request<DNSResponse>('GET', `/kernel/dns/query?name=${encodeURIComponent(name)}&type=${encodeURIComponent(type)}`)

const RR_TYPES: Record<number, string> = { 1: 'A', 2: 'NS', 5: 'CNAME', 6: 'SOA', 12: 'PTR', 15: 'MX', 16: 'TXT', 28: 'AAAA', 33: 'SRV', 65: 'HTTPS' }
const RCODES: Record<number, string> = { 1: '查询格式错误', 2: '服务器失败', 3: '域名不存在', 5: '拒绝查询' }

export const rrTypeName = (t: number) => RR_TYPES[t] ?? `TYPE${t}`
/** 把状态码翻译成给用户看的原因；成功时返回空。 */
export const dnsStatusText = (status: number) => (status === 0 ? '' : (RCODES[status] ?? `查询失败（状态码 ${status}）`))

const v4 = (ip: string): number[] | null => {
  const m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)$/.exec(ip)
  return m ? m.slice(1).map(Number) : null
}

/** IP 是否落在 IPv4 网段里（如 198.18.0.1/16）；网段或 IP 写法不对时返回 false。 */
export function inIPv4Range(ip: string, cidr: string): boolean {
  const [base, bitsRaw, ...rest] = cidr.split('/')
  const bits = Number(bitsRaw)
  const a = v4(base)
  const b = v4(ip)
  if (!a || !b || rest.length || !Number.isInteger(bits) || bits < 0 || bits > 32) return false
  const toNum = (x: number[]) => ((x[0] << 24) | (x[1] << 16) | (x[2] << 8) | x[3]) >>> 0
  const shift = 32 - bits
  return shift === 32 || (toNum(a) >>> shift) === (toNum(b) >>> shift)
}

/** 重启内核：内核自己重新执行一次（分组选择保留，临时的运行参数恢复），期间几秒不可用。 */
export const restartKernel = () => request<{ status: string }>('POST', '/kernel/restart')

/** 重启后等内核恢复：先等一会儿，再每隔一段时间试一次，最多试 tries 次。 */
export async function waitKernel(probe: () => Promise<unknown>, opts = { firstMs: 1500, gapMs: 1000, tries: 30 }): Promise<boolean> {
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
  await sleep(opts.firstMs)
  for (let i = 0; i < opts.tries; i++) {
    try {
      await probe()
      return true
    } catch {
      // 还没起来，接着等
    }
    await sleep(opts.gapMs)
  }
  return false
}

// ---------- 代理 ----------

/** 内核里的一个代理：分组带 all；节点带 history、alive 和所属订阅。 */
export interface KernelProxy {
  name: string
  /** 分组：Selector / URLTest / Fallback / LoadBalance；节点：Shadowsocks、Socks5 等协议名 */
  type: string
  now?: string
  all?: string[]
  /** url-test / fallback 分组被固定时，是要使用的节点名 */
  fixed?: string
  testUrl?: string
  hidden?: boolean
  alive?: boolean
  /** 各次测速的记录（不区分测速地址） */
  history?: { time: string; delay: number }[]
  /** 按测速地址分开的记录 */
  extra?: Record<string, { alive?: boolean; history?: { time: string; delay: number }[] }>
  'provider-name'?: string
}

/** 内核里的订阅（proxy provider）；vehicleType 为 Compatible 的是内核自带的那个，装着内置项和分组。 */
export interface KernelProvider {
  name: string
  type: string
  vehicleType: string
  proxies: KernelProxy[]
  testUrl?: string
  updatedAt?: string
  subscriptionInfo?: { upload: number; download: number; total: number; expire: number }
}

export const getProxies = () => request<{ proxies: Record<string, KernelProxy> }>('GET', '/kernel/proxies')
export const getProviders = () => request<{ providers: Record<string, KernelProvider> }>('GET', '/kernel/providers/proxies')

/** 内核的 /proxies 里只有分组和内置项，订阅里的节点在各订阅下面：这里把它们并进同一张表。 */
export function mergeProviderNodes(proxies: Record<string, KernelProxy>, providers: Record<string, KernelProvider>): Record<string, KernelProxy> {
  const out: Record<string, KernelProxy> = { ...proxies }
  for (const p of Object.values(providers)) {
    if (p.vehicleType === 'Compatible') continue
    for (const n of p.proxies ?? []) if (!isGroup(n)) out[n.name] = n
  }
  return out
}

export interface ProxyOption {
  name: string
  kind: 'group' | 'builtin' | 'node'
  /** 节点的协议，或分组的类型 */
  type?: string
  /** 节点所属的订阅（内核里的名称） */
  provider?: string
  proxy?: KernelProxy
}

export interface ProxyGroupView {
  name: string
  type: GroupType
  now?: string
  fixed?: string
  testUrl: string
  /** 出口地区探测自动生成的分组 */
  auto?: Group['auto']
  options: ProxyOption[]
}

const KERNEL_GROUP_TYPES: Record<string, GroupType> = { Selector: 'select', URLTest: 'url-test', Fallback: 'fallback', LoadBalance: 'load-balance' }

/** 与 mihomo 的默认测速地址一致；内核的分组没带 testUrl 时用它。 */
export const DEFAULT_TEST_URL = 'https://www.gstatic.com/generate_204'

export const isGroup = (p?: KernelProxy): boolean => Array.isArray(p?.all)

/** 最近一次测速的延迟：0 表示超时，undefined 表示没测过。给了测速地址时优先看该地址下的记录（内核按地址分开记）。 */
export function lastDelay(p?: KernelProxy, url?: string): number | undefined {
  const own = url ? p?.extra?.[url]?.history : undefined
  return (own?.length ? own : p?.history)?.at(-1)?.delay
}

function optionOf(proxies: Record<string, KernelProxy>, name: string): ProxyOption {
  const p = proxies[name]
  const kind: ProxyOption['kind'] = p && isGroup(p) ? 'group' : (BUILTINS as string[]).includes(name) ? 'builtin' : 'node'
  return { name, kind, type: p?.type, provider: kind === 'node' ? p?.['provider-name'] : undefined, proxy: p }
}

/** 选项在这个分组的测速地址下最近一次的延迟：0 表示超时，undefined 表示没测过（分组和内置项不测速）。 */
export function optionDelay(g: ProxyGroupView, o: ProxyOption): number | undefined {
  return o.kind === 'node' ? lastDelay(o.proxy, g.testUrl) : undefined
}

/** 内核里的分组，按已应用配置里的顺序排列，跳过内核自动生成的 GLOBAL；没有已应用配置时按内核顺序。 */
export function proxyGroups(proxies: Record<string, KernelProxy>, applied?: Snapshot | null): ProxyGroupView[] {
  const order = applied ? [...applied.groups].sort((a, b) => a.order - b.order).map((g) => g.name) : []
  const rank = (name: string) => {
    const i = order.indexOf(name)
    return i < 0 ? Number.MAX_SAFE_INTEGER : i
  }
  return Object.keys(proxies)
    .filter((n) => n !== 'GLOBAL' && isGroup(proxies[n]) && !proxies[n].hidden)
    .sort((a, b) => rank(a) - rank(b))
    .map((name) => {
      const p = proxies[name]
      const cfg = applied?.groups.find((g) => g.name === name)
      return { name, type: KERNEL_GROUP_TYPES[p.type] ?? 'select', now: p.now, fixed: p.fixed || undefined, testUrl: p.testUrl || cfg?.testUrl || DEFAULT_TEST_URL, auto: cfg?.auto, options: (p.all ?? []).map((n) => optionOf(proxies, n)) }
    })
}

/** 分组当前的选择逐层展开（[分组选的, 它选的, …]，最后一项是实际出口）。 */
export function selectionChain(proxies: Record<string, KernelProxy>, group: string, maxDepth = 10): string[] {
  const chain: string[] = []
  for (let cur = proxies[group]?.now; cur && chain.length < maxDepth; cur = isGroup(proxies[cur]) ? proxies[cur].now : undefined) chain.push(cur)
  return chain
}

/** 某个订阅（内核里的名称）下的节点。 */
export const providerNodes = (proxies: Record<string, KernelProxy>, provider: string): KernelProxy[] => Object.values(proxies).filter((p) => p['provider-name'] === provider)

/** 切换分组的选择；在 url-test / fallback 分组上是固定到该节点。 */
export async function selectProxy(group: string, name: string) {
  await send('PUT', `/kernel/proxies/${encodeURIComponent(group)}`, { name })
}

/** 取消固定，恢复自动选择（只有 url-test / fallback 分组有固定）。 */
export async function unfixProxy(group: string) {
  await send('DELETE', `/kernel/proxies/${encodeURIComponent(group)}`)
}

/** 测订阅里一个节点的延迟（内核的接口挂在订阅下面）；测不通时内核返回 504 / 503，按超时（0）处理。 */
export async function testProxyDelay(provider: string, name: string, url: string, timeoutMs = 5000): Promise<number> {
  try {
    const r = await request<{ delay: number }>('GET', `/kernel/providers/proxies/${encodeURIComponent(provider)}/${encodeURIComponent(name)}/healthcheck?timeout=${timeoutMs}&url=${encodeURIComponent(url)}`)
    return r.delay
  } catch (e) {
    if (e instanceof ApiError && (e.status === 504 || e.status === 503)) return 0
    throw e
  }
}

/** 整组测速，返回测通的节点的延迟（测不通的不在结果里）；内核会同时取消该分组的固定。全部测不通时抛出 504。 */
export const testGroupDelay = (group: string, url: string, timeoutMs = 5000) =>
  request<Record<string, number>>('GET', `/kernel/group/${encodeURIComponent(group)}/delay?timeout=${timeoutMs}&url=${encodeURIComponent(url)}`)

/** 让内核在后台测一遍订阅里的全部节点（立即返回）。 */
export async function healthcheckProvider(name: string) {
  await send('GET', `/kernel/providers/proxies/${encodeURIComponent(name)}/healthcheck`)
}

// ---------- 运行规则 ----------

export interface KernelRule {
  index: number
  /** 内核的类型名，如 DomainSuffix、Match */
  type: string
  payload: string
  proxy: string
  extra?: { disabled?: boolean; hitCount?: number; hitAt?: string; missCount?: number }
}

export interface RuntimeRuleRow {
  index: number
  type: string
  payload: string
  target: string
  /** 内核统计的累计命中次数（热加载后重新计数） */
  hits: number
  hitAt?: string
  disabled: boolean
}

export const getRules = () => request<{ rules: KernelRule[] }>('GET', '/kernel/rules')

/** 内核的规则列表：类型和内容换成页面上的写法（已应用快照里启用的规则与内核列表一一对应），目标和命中次数来自内核。
 *  对不上时（例如读取期间刚好应用了新版本）直接显示内核给的类型和内容。 */
export function runtimeRules(kr: KernelRule[], applied?: Snapshot | null): RuntimeRuleRow[] {
  const mine = applied ? applied.rules.filter((r) => r.enabled).sort((a, b) => a.order - b.order) : []
  const same = mine.length === kr.length && mine.every((r, i) => kr[i].payload === r.value)
  return kr.map((r, i) => ({
    index: r.index,
    type: same ? mine[i].type : r.type,
    payload: same ? mine[i].value : r.payload,
    target: r.proxy,
    hits: r.extra?.hitCount ?? 0,
    hitAt: r.extra?.hitAt || undefined,
    disabled: !!r.extra?.disabled,
  }))
}

// ---------- 连接 ----------

export async function closeConnection(id: string) {
  await send('DELETE', `/kernel/connections/${encodeURIComponent(id)}`)
}

export async function closeAllConnections() {
  await send('DELETE', '/kernel/connections')
}
