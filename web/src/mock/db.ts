import type { AppState, KernelName, ProxyNode, Revision, Snapshot } from '../types'
import { hashSnapshot, renderConfig } from './render'
import { KERNEL_VERSION, RULESET_PRESETS, remoteSubscription, seedSnapshots } from './seed'

export interface ProviderCache {
  nodes: ProxyNode[]
  updatedAt: number
  userinfo?: { upload: number; download: number; total: number; expire: number }
  lastError?: string
}

export interface StagedContent {
  url: string
  nodes: ProxyNode[]
  filteredCount: number
}

export interface RuntimeSettings {
  mode: 'rule' | 'global' | 'direct'
  logLevel: 'debug' | 'info' | 'warning' | 'error' | 'silent'
  kernelStartedAt: number
}

export interface ExportLink {
  id: string
  name: string
  token: string
  includeTun: boolean
  createdAt: number
  lastFetchedAt: number
  fetchCount: number
  lastIp?: string
  allowPublic: boolean
  publicFetchCount: number
  lastSource?: 'lan' | 'public'
}

export interface PublicAccess {
  enabled: boolean
  baseUrl: string
  listen: string
  trustedProxies: string[]
}

export interface DB {
  working: Snapshot
  revisions: Revision[]
  state: AppState
  providers: Record<string, ProviderCache>
  staged: Record<string, StagedContent>
  ruleSetMeta: Record<string, { entries: number; updatedAt: number }>
  selections: Record<string, string>
  fixed: Record<string, string>
  runtime: RuntimeSettings
  kernel: KernelName
  exports: ExportLink[]
  publicAccess: PublicAccess
  password: string
}

const KEY = 'junction-demo-db-v6'

export const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T

function seed(): DB {
  const now = Date.now()
  const snaps = seedSnapshots()
  const revisions: Revision[] = snaps.map((x, i) => ({
    id: i + 1,
    createdAt: now - x.ago,
    message: x.message,
    snapshot: x.snapshot,
    snapshotHash: hashSnapshot(x.snapshot),
    renderedYaml: renderConfig(x.snapshot, 'mihomo', { mask: false }).text,
  }))
  const last = revisions[revisions.length - 1]
  const providers: Record<string, ProviderCache> = {}
  for (const s of last.snapshot.subscriptions) {
    const nodes = remoteSubscription(s.url).nodes
    providers[s.id] = {
      nodes,
      updatedAt: now - (s.id === 's_air' ? 22 * 60_000 : 7 * 3600_000),
      userinfo:
        s.id === 's_air'
          ? { upload: 8.2e9, download: 187.6e9, total: 500e9, expire: Math.floor(new Date('2027-03-01').getTime() / 1000) }
          : { upload: 3.1e9, download: 41.9e9, total: 500e9, expire: Math.floor((now + 23 * 86400_000) / 1000) },
    }
  }
  // JMS 订阅后来多出一个 c71s5，尚未探测地区
  const ruleSetMeta: Record<string, { entries: number; updatedAt: number }> = {}
  for (const r of last.snapshot.ruleSets) {
    if (r.kind === 'remote') ruleSetMeta[r.id] = { entries: RULESET_PRESETS.find((p) => p.name === r.name)?.entries ?? 100, updatedAt: now - 5 * 3600_000 }
  }
  return {
    working: clone(last.snapshot),
    revisions,
    state: { appliedRevisionId: last.id, workingVersion: 1, autoApply: false },
    providers,
    staged: {},
    ruleSetMeta,
    selections: { g_select: 'g_auto', g_media: 'g_hk', g_ai: 'g_us', g_final: 'g_select', g_jms_other: 'c71s5' },
    fixed: {},
    runtime: { mode: 'rule', logLevel: 'info', kernelStartedAt: now - 3 * 86400_000 - 4 * 3600_000 },
    kernel: 'mihomo',
    exports: [
      { id: 'e_phone', name: '我的 iPhone', token: 'k7Qe2xV9mTzR4pLa8sWc1nYb6uHd3gJf', includeTun: false, createdAt: now - 6 * 86400_000, lastFetchedAt: now - 9 * 3600_000, fetchCount: 31, lastIp: '192.168.1.31', allowPublic: false, publicFetchCount: 0, lastSource: 'lan' },
      { id: 'e_laptop', name: '工作笔记本', token: 'Zp4Lm8Qx2Rv6Tn1Bw9Kc3Hy7Gd5Fs0Ja', includeTun: true, createdAt: now - 2 * 86400_000, lastFetchedAt: now - 2 * 86400_000 + 60_000, fetchCount: 2, lastIp: '192.168.1.23', allowPublic: false, publicFetchCount: 0, lastSource: 'lan' },
    ],
    publicAccess: { enabled: false, baseUrl: '', listen: '127.0.0.1:8081', trustedProxies: ['127.0.0.1', '::1'] },
    password: 'admin',
  }
}

let cache: DB | null = null
let lastRaw: string | null = null

export function db(): DB {
  if (cache) return cache
  const raw = localStorage.getItem(KEY)
  if (raw) {
    try {
      cache = JSON.parse(raw) as DB
      lastRaw = raw
      return cache
    } catch {
      /* 损坏时重建 */
    }
  }
  cache = seed()
  persist()
  return cache
}

export function persist() {
  if (!cache) return
  lastRaw = JSON.stringify(cache)
  localStorage.setItem(KEY, lastRaw)
}

/** 只有其他标签页写过数据时才重新读取（用于演示多标签并发编辑时的 409），同一标签页内始终是同一个对象 */
export function reload() {
  const raw = localStorage.getItem(KEY)
  if (cache && raw === lastRaw) return cache
  cache = null
  return db()
}

export function resetDemo() {
  localStorage.removeItem(KEY)
  cache = null
  lastRaw = null
  db()
}

export function appliedRevision(d = db()): Revision {
  return d.revisions.find((r) => r.id === d.state.appliedRevisionId)!
}

export const kernelVersions = KERNEL_VERSION
