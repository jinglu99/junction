/**
 * 运行时功能（7.1 节）的模拟：对应经 /mihomo/* 白名单反代的 mihomo 接口。
 * 真实实现里 traffic / memory / connections / logs 是 WebSocket，这里用定时器模拟。
 */
import { reactive } from 'vue'
import type { Group, Snapshot } from '../types'
import { appliedRevision, clone, persist, reload, kernelVersions, type DB } from '../mock/db'
import { setReloadDropHandler } from './index'
import { KERNEL_LABEL } from '../mock/render'
import { inlineCount } from '../mock/inline'
import { currentOf, groupOptions, matchHost, nodeDelay, resolveChain, subscriptionNodes } from '../mock/match'

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

export interface Connection {
  id: string
  host: string
  port: number
  network: 'tcp' | 'udp'
  sourceIP: string
  device: string
  rule: string
  rulePayload: string
  chains: string[]
  upload: number
  download: number
  upSpeed: number
  downSpeed: number
  start: number
  closedAt?: number
  process?: string
}

export interface LogLine {
  id: number
  time: number
  level: 'debug' | 'info' | 'warning' | 'error'
  text: string
}

const DEVICES: Record<string, string> = {
  '192.168.1.23': 'MacBook',
  '192.168.1.31': 'iPhone',
  '192.168.1.45': 'Apple TV',
  '192.168.1.52': 'Windows 台式机',
  '192.168.1.60': 'iPad',
}

const HOSTS: { host: string; port: number; weight: number; heavy?: boolean; udp?: boolean }[] = [
  { host: 'www.google.com', port: 443, weight: 4 },
  { host: 'www.youtube.com', port: 443, weight: 2 },
  { host: 'rr3---sn-i3b7kn7s.googlevideo.com', port: 443, weight: 2, heavy: true, udp: true },
  { host: 'api.anthropic.com', port: 443, weight: 2 },
  { host: 'claude.ai', port: 443, weight: 2 },
  { host: 'chatgpt.com', port: 443, weight: 2 },
  { host: 'github.com', port: 443, weight: 3 },
  { host: 'objects.githubusercontent.com', port: 443, weight: 1, heavy: true },
  { host: 'www.netflix.com', port: 443, weight: 1 },
  { host: 'ipv4-c001-hkg001-ix.1.oca.nflxvideo.net', port: 443, weight: 1, heavy: true },
  { host: 'www.bilibili.com', port: 443, weight: 3 },
  { host: 'upos-sz-mirrorcos.bilivideo.com', port: 443, weight: 1, heavy: true },
  { host: 'www.baidu.com', port: 443, weight: 3 },
  { host: 'api.weibo.com', port: 443, weight: 1 },
  { host: 'gateway.icloud.com', port: 443, weight: 2 },
  { host: '91.108.56.130', port: 443, weight: 1 },
  { host: 'www.zhihu.com', port: 443, weight: 2 },
  { host: 'nyaa.si', port: 443, weight: 1 },
  { host: 'time.apple.com', port: 123, weight: 1, udp: true },
  { host: 'mtalk.google.com', port: 5228, weight: 1 },
]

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
  restarting: false,
})

let timer: number | undefined
let seq = 0
let logSeq = 0

function pickHost() {
  const total = HOSTS.reduce((a, b) => a + b.weight, 0)
  let r = Math.random() * total
  for (const h of HOSTS) {
    r -= h.weight
    if (r <= 0) return h
  }
  return HOSTS[0]
}

function pushLog(level: LogLine['level'], text: string) {
  live.logs.push({ id: ++logSeq, time: Date.now(), level, text })
  if (live.logs.length > 1000) live.logs.splice(0, live.logs.length - 1000)
}

function newConnection(d: DB, s: Snapshot): Connection | null {
  const h = pickHost()
  const ips = Object.keys(DEVICES)
  const src = ips[Math.floor(Math.random() * ips.length)]
  const m = matchHost(d, s, h.host, h.port)
  if (!m) return null
  const mode = d.runtime.mode
  const firstGroup = [...s.groups].sort((a, b) => a.order - b.order)[0]
  const chains = mode === 'direct' ? ['DIRECT'] : mode === 'global' ? ['GLOBAL', ...(firstGroup ? resolveChain(d, s, firstGroup.id).slice(-1) : ['DIRECT'])] : m.chain
  const c: Connection = {
    id: `c${++seq}`,
    host: h.host,
    port: h.port,
    network: h.udp ? 'udp' : 'tcp',
    sourceIP: src,
    device: DEVICES[src],
    rule: mode === 'rule' ? m.rule.type : mode === 'global' ? 'Global' : 'Direct',
    rulePayload: mode === 'rule' ? m.payload : '',
    chains: [...chains].reverse(),
    upload: 0,
    download: 0,
    upSpeed: 0,
    downSpeed: 0,
    start: Date.now(),
    process: src === '192.168.1.23' ? ['Google Chrome', 'Claude', 'git', 'Telegram'][seq % 4] : undefined,
  }
  ;(c as Connection & { heavy?: boolean }).heavy = h.heavy
  const last = c.chains[0]
  const using = c.chains.length > 1 ? `${c.chains[c.chains.length - 1]}[${c.chains[0]}]` : c.chains[0]
  if (d.runtime.logLevel === 'debug' || d.runtime.logLevel === 'info')
    pushLog('info', `[${c.network.toUpperCase()}] ${src}:${50000 + (seq % 9000)} --> ${h.host}:${h.port} match ${c.rule}${c.rulePayload ? `(${c.rulePayload})` : ''} using ${using}`)
  if (last !== 'DIRECT' && nodeDelay(last) === 0 && Math.random() < 0.5) pushLog('warning', `[TCP] dial ${c.chains[c.chains.length - 1]} (match ${c.rule}/${c.rulePayload}) ${src} --> ${h.host}:${h.port} error: ${last} connect timeout`)
  return c
}

function tick() {
  if (live.restarting) return
  const d = reload()
  const s = appliedRevision(d).snapshot
  // 新连接
  const want = 26 + Math.round(Math.sin(Date.now() / 20000) * 8)
  let spawn = live.connections.length < want ? 3 : Math.random() < 0.6 ? 1 : 0
  while (spawn-- > 0) {
    const c = newConnection(d, s)
    if (c) live.connections.push(c)
  }
  // 更新速率
  let up = 0
  let down = 0
  for (const c of live.connections) {
    const heavy = (c as Connection & { heavy?: boolean }).heavy
    c.downSpeed = Math.max(0, (heavy ? 1_800_000 : 12_000) * (0.4 + Math.random()) * (Math.random() < 0.3 ? 0 : 1))
    c.upSpeed = Math.max(0, c.downSpeed * (0.02 + Math.random() * 0.05) + (Math.random() < 0.5 ? 400 : 0))
    c.download += c.downSpeed
    c.upload += c.upSpeed
    up += c.upSpeed
    down += c.downSpeed
  }
  // 关闭连接
  const now = Date.now()
  for (let i = live.connections.length - 1; i >= 0; i--) {
    const c = live.connections[i]
    const age = now - c.start
    if ((age > 4000 && Math.random() < 0.06) || age > 120_000) closeLocal(i)
  }
  live.up = up
  live.down = down
  live.upTotal += up
  live.downTotal += down
  live.memory = 58_000_000 + Math.round(Math.sin(now / 15000) * 6_000_000 + Math.random() * 2_000_000)
  live.history.push({ t: now, up, down })
  if (live.history.length > 120) live.history.shift()
  if (Math.random() < 0.04) pushLog('debug', `[DNS] resolve ${pickHost().host} --> 198.18.${Math.floor(Math.random() * 255)}.${Math.floor(Math.random() * 255)} (fake-ip)`)
  if (Math.random() < 0.01) pushLog('info', `[Provider] ${s.subscriptions[0]?.name ?? 'provider'} health check finished`)
  if (Math.random() < 0.006) pushLog('error', '[DNS] https://doh.pub/dns-query: context deadline exceeded')
}

function closeLocal(i: number) {
  const [c] = live.connections.splice(i, 1)
  c.closedAt = Date.now()
  c.upSpeed = 0
  c.downSpeed = 0
  live.closed.unshift(c)
  if (live.closed.length > 300) live.closed.pop()
}

export function startRuntime() {
  if (timer) return
  setReloadDropHandler(() => {
    const n = live.connections.length
    for (let i = live.connections.length - 1; i >= 0; i--) closeLocal(i)
    pushLog('warning', `[sing-box] reload: ${n} connections closed, inbounds restarted`)
  })
  const d = reload()
  live.upTotal = 3.8e9
  live.downTotal = 61.2e9
  const now = Date.now()
  for (let i = 60; i > 0; i--) live.history.push({ t: now - i * 1000, up: 40_000 + Math.random() * 60_000, down: 400_000 + Math.random() * 2_400_000 })
  pushLog('info', `Start initial configuration in progress`)
  pushLog('info', `Mixed(http+socks) proxy listening at: [::]:7890`)
  pushLog('info', `DNS server(UDP) listening at: [::]:53`)
  pushLog('info', `[TUN] Tun adapter listening at: Meta(198.18.0.1/30), mtu: 9000, auto route: true, auto redir: true, ip stack: Mixed`)
  pushLog('info', `RESTful API listening at: 127.0.0.1:9090`)
  pushLog('info', `Initial configuration complete, total time: 213ms`)
  void d
  tick()
  timer = window.setInterval(tick, 1000)
}

// ---------- 概览 ----------
export function version() {
  const k = reload().kernel
  return { version: kernelVersions[k], kernel: k, label: KERNEL_LABEL[k] }
}

export function kernelInfo() {
  const d = reload()
  return { mode: d.runtime.mode, logLevel: d.runtime.logLevel, startedAt: d.runtime.kernelStartedAt }
}

// ---------- 代理 ----------
export interface ProxyGroupView {
  id: string
  name: string
  type: Group['type']
  now?: string
  fixed?: string
  auto?: Group['auto']
  options: { id: string; name: string; kind: 'group' | 'builtin' | 'node'; type?: string; delay?: number }[]
}

const delays = reactive<Record<string, number>>({})
let delaySalt = 0

export function proxyGroups(): ProxyGroupView[] {
  const d = reload()
  const s = appliedRevision(d).snapshot
  return [...s.groups]
    .sort((a, b) => a.order - b.order)
    .map((g) => ({
      id: g.id,
      name: g.name,
      type: g.type,
      auto: g.auto,
      now: currentOf(d, s, g, delaySalt),
      fixed: g.type !== 'select' ? d.fixed[g.id] : undefined,
      options: groupOptions(d, s, g).map((o) => ({ ...o, delay: o.kind === 'node' ? delayOf(o.id) : undefined })),
    }))
}

export function groupNowName(id: string): string {
  const d = reload()
  const s = appliedRevision(d).snapshot
  const g = s.groups.find((x) => x.id === id)
  if (!g) return id
  const cur = currentOf(d, s, g, delaySalt)
  return s.groups.find((x) => x.id === cur)?.name ?? cur ?? ''
}

export async function selectProxy(groupId: string, option: string) {
  await sleep(120)
  const d = reload()
  d.selections[groupId] = option
  persist()
  pushLog('info', `[Proxy] ${groupId} selected ${option}`)
}

export async function fixProxy(groupId: string, option: string | null) {
  await sleep(120)
  const d = reload()
  if (option) d.fixed[groupId] = option
  else delete d.fixed[groupId]
  persist()
}

export async function testDelay(names: string[]) {
  delaySalt++
  await Promise.all(
    names.map(async (n, i) => {
      await sleep(200 + i * 40 + Math.random() * 400)
      delays[n] = nodeDelay(n, delaySalt % 3)
    }),
  )
}

/** 未手动测速时，显示内核上次健康检查的延迟 */
export function delayOf(name: string) {
  return delays[name] ?? nodeDelay(name)
}

export interface ProviderView {
  id: string
  name: string
  count: number
  updatedAt: number
  userinfo?: { upload: number; download: number; total: number; expire: number }
  lastError?: string
  vehicle: 'HTTP'
}

export function proxyProviders(): ProviderView[] {
  const d = reload()
  const s = appliedRevision(d).snapshot
  return s.subscriptions
    .filter((x) => x.enabled)
    .map((x) => ({
      id: x.id,
      name: x.name,
      count: subscriptionNodes(d, s, x.id).length,
      updatedAt: d.providers[x.id]?.updatedAt ?? 0,
      userinfo: d.providers[x.id]?.userinfo,
      lastError: d.providers[x.id]?.lastError,
      vehicle: 'HTTP' as const,
    }))
}

export async function healthcheck(providerId: string) {
  const d = reload()
  const s = appliedRevision(d).snapshot
  await testDelay(subscriptionNodes(d, s, providerId).map((n) => n.name))
}

// ---------- 规则（运行中） ----------
export function runtimeRules() {
  const d = reload()
  const s = appliedRevision(d).snapshot
  return [...s.rules]
    .sort((a, b) => a.order - b.order)
    .filter((r) => r.enabled)
    .map((r, i) => {
      const hits = live.closed.concat(live.connections).filter((c) => c.rule === r.type && c.rulePayload === r.value).length
      return { index: i, type: r.type, payload: r.value, proxy: s.groups.find((g) => g.id === r.target)?.name ?? r.target, hits: hits * 7 + ((i * 37) % 23) }
    })
}

export function runtimeRuleSets() {
  const d = reload()
  const s = appliedRevision(d).snapshot
  return s.ruleSets.map((r) => ({ id: r.id, name: r.name, behavior: r.behavior, format: r.kind === 'inline' ? 'inline' : ((d.kernel === 'mihomo' ? r.sources.mihomo?.format : r.sources.singbox?.format) ?? '—'), entries: r.kind === 'inline' ? inlineCount(r.entries ?? []) : (d.ruleSetMeta[r.id]?.entries ?? 0), updatedAt: r.kind === 'inline' ? 0 : (d.ruleSetMeta[r.id]?.updatedAt ?? 0), kind: r.kind }))
}

// ---------- 连接 ----------
export async function closeConnection(id: string) {
  const i = live.connections.findIndex((c) => c.id === id)
  if (i >= 0) closeLocal(i)
}

export async function closeAllConnections() {
  for (let i = live.connections.length - 1; i >= 0; i--) closeLocal(i)
}

// ---------- 设置 ----------
export async function patchConfigs(body: { mode?: DB['runtime']['mode']; 'log-level'?: DB['runtime']['logLevel'] }) {
  await sleep(150)
  const d = reload()
  if (body.mode) d.runtime.mode = body.mode
  if (body['log-level']) d.runtime.logLevel = body['log-level']
  persist()
  pushLog('info', `[API] PATCH /configs ${JSON.stringify(body)}`)
}

export async function updateGeo() {
  await sleep(1500)
  pushLog('info', '[GEO] update GEO databases success')
}

export async function flushFakeIp() {
  await sleep(200)
  pushLog('info', '[API] fake-ip cache flushed')
}

export async function flushDns() {
  await sleep(200)
  pushLog('info', '[API] dns cache flushed')
}

export async function dnsQuery(name: string, type: string) {
  await sleep(350)
  const fake = `198.18.${name.length}.${(name.charCodeAt(0) * 3) % 255}`
  const real = `104.18.${name.length * 3}.${(name.charCodeAt(1) || 7) % 255}`
  return {
    Status: 0,
    Question: [{ name: `${name}.`, qtype: type === 'AAAA' ? 28 : 1, qclass: 1 }],
    Answer:
      type === 'AAAA'
        ? [{ name: `${name}.`, type: 28, TTL: 1, data: '2606:4700::6812:1a2b' }]
        : [
            { name: `${name}.`, type: 1, TTL: 1, data: /baidu|qq|bilibili/.test(name) ? real : fake },
          ],
  }
}

export async function restartKernel() {
  live.restarting = true
  pushLog('warning', '[API] restart requested')
  live.connections.splice(0).forEach((c) => {
    c.closedAt = Date.now()
    live.closed.unshift(c)
  })
  await sleep(2500)
  const d = reload()
  d.runtime.kernelStartedAt = Date.now()
  // 重启后 PATCH 的运行参数丢失，恢复为配置文件中的值
  d.runtime.mode = 'rule'
  d.runtime.logLevel = 'info'
  persist()
  live.restarting = false
  pushLog('info', d.kernel === 'singbox' ? 'sing-box started (0.31s)' : 'Initial configuration complete, total time: 238ms')
}

export function _snapshotForDebug() {
  return clone(appliedRevision(reload()).snapshot)
}
