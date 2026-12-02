/**
 * Demo 阶段的 API 层：接口形状对齐设计文档第 6 节，数据由前端内存 + localStorage 模拟。
 * 完整开发时把这里换成 fetch('/api/...') 即可，页面代码不需要改。
 */
import type { ApplyStep, BaseSettings, Capabilities, DiffItem, Group, KernelName, ProbeResult, Revision, Rule, RuleSet, Snapshot, Subscription, ValidationError } from '../types'
import { clone, db, persist, reload, appliedRevision, resetDemo, kernelVersions, type DB, type ExportLink, type PublicAccess } from '../mock/db'
import { CAPABILITIES, checkOverrides, compatIssues, diffSnapshots, hashSnapshot, kernelTest, maskUrl, renderConfig, structuralCheck, type RenderCtx } from '../mock/render'
import { COUNTRY_NAME, NODE_COUNTRY, remoteSubscription, RULESET_PRESETS } from '../mock/seed'
import { groupProviderNodes, matchHost, subscriptionNodes, type MatchResult } from '../mock/match'

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public errors: ValidationError[] = [],
  ) {
    super(message)
  }
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
const uid = (p: string) => `${p}_${Math.random().toString(36).slice(2, 9)}`

export interface StateInfo {
  workingVersion: number
  appliedRevisionId: number
  autoApply: boolean
  pending: DiffItem[]
}

export function getState(): StateInfo {
  const d = reload()
  const applied = appliedRevision(d)
  const pending = hashSnapshot(d.working) === applied.snapshotHash ? [] : diffSnapshots(applied.snapshot, d.working)
  return { workingVersion: d.state.workingVersion, appliedRevisionId: d.state.appliedRevisionId, autoApply: d.state.autoApply, pending }
}

export function getWorking(): Snapshot {
  return clone(reload().working)
}

export function getApplied(): Snapshot {
  return clone(appliedRevision(reload()).snapshot)
}

/** 写工作副本：带 If-Match 版本号；只拒绝本次修改新引入的结构错误 */
async function mutate(expectedVersion: number, fn: (s: Snapshot, d: DB) => void): Promise<number> {
  await sleep(120)
  const d = reload()
  if (d.state.workingVersion !== expectedVersion) {
    throw new ApiError(409, '配置已在其他页面被修改，请刷新后再保存')
  }
  const before = new Set(structuralCheck(d.working).map((e) => e.message))
  const draft = clone(d.working)
  fn(draft, d)
  const introduced = structuralCheck(draft).filter((e) => !before.has(e.message))
  if (introduced.length) throw new ApiError(422, introduced[0].message, introduced)
  d.working = draft
  d.state.workingVersion++
  persist()
  return d.state.workingVersion
}

function renumber(rules: Rule[]) {
  rules.sort((a, b) => a.order - b.order).forEach((r, i) => (r.order = i + 1))
}

// ---------- 规则 ----------
export function putRules(v: number, rules: Rule[]) {
  return mutate(v, (s) => {
    s.rules = clone(rules)
    renumber(s.rules)
  })
}

export function saveRule(v: number, rule: Rule, insertBeforeMatch = true) {
  return mutate(v, (s) => {
    const i = s.rules.findIndex((r) => r.id === rule.id)
    if (i >= 0) s.rules[i] = clone(rule)
    else {
      const r = clone(rule)
      r.id = uid('rule')
      const sorted = [...s.rules].sort((a, b) => a.order - b.order)
      const match = sorted.findIndex((x) => x.type === 'MATCH')
      if (insertBeforeMatch && match >= 0 && r.type !== 'MATCH') {
        r.order = sorted[match].order - 0.5
      } else r.order = (sorted.at(-1)?.order ?? 0) + 1
      s.rules.push(r)
    }
    renumber(s.rules)
  })
}

export function deleteRules(v: number, ids: string[]) {
  return mutate(v, (s) => {
    s.rules = s.rules.filter((r) => !ids.includes(r.id))
    renumber(s.rules)
  })
}

// ---------- 分组 ----------
export function saveGroup(v: number, g: Group) {
  return mutate(v, (s) => {
    const i = s.groups.findIndex((x) => x.id === g.id)
    if (i >= 0) s.groups[i] = clone(g)
    else s.groups.push({ ...clone(g), id: uid('g'), order: Math.max(0, ...s.groups.map((x) => x.order)) + 1 })
  })
}

export function reorderGroups(v: number, ids: string[]) {
  return mutate(v, (s) => {
    for (const g of s.groups) g.order = ids.indexOf(g.id)
  })
}

export function groupReferences(s: Snapshot, id: string): string[] {
  const refs: string[] = []
  for (const g of s.groups) if (g.members.includes(id)) refs.push(`分组「${g.name}」`)
  s.rules.forEach((r) => r.target === id && refs.push(`规则 ${r.type}${r.value ? ',' + r.value : ''}`))
  for (const x of s.subscriptions) if (x.viaGroup === id) refs.push(`订阅「${x.name}」的拉取分组`)
  for (const x of s.ruleSets) if (x.viaGroup === id) refs.push(`规则集「${x.name}」的拉取分组`)
  return refs
}

export async function deleteGroup(v: number, id: string) {
  const refs = groupReferences(reload().working, id)
  if (refs.length) throw new ApiError(422, `该分组仍被引用：${refs.slice(0, 3).join('、')}${refs.length > 3 ? ` 等 ${refs.length} 处` : ''}`)
  return mutate(v, (s) => {
    s.groups = s.groups.filter((g) => g.id !== id)
  })
}

// ---------- 订阅 ----------
const probeCache = new Map<string, ProbeResult>()

export async function testSubscription(url: string, filter?: string, viaGroup?: string): Promise<ProbeResult> {
  const remote = remoteSubscription(url)
  if (remote.needProxy && !viaGroup) {
    await sleep(1800)
    const r: ProbeResult = { ok: false, reason: '请求超时（15 秒）：该地址直连不通，可以设置「经分组拉取」后重试', nodes: [], protocols: {}, filteredCount: 0 }
    probeCache.set(url, r)
    return r
  }
  await sleep(700 + Math.random() * 600)
  let r: ProbeResult
  if (remote.status !== 200) r = { ok: false, status: remote.status, reason: `HTTP ${remote.status}`, nodes: [], protocols: {}, filteredCount: 0 }
  else if (remote.contentType === 'text/html') r = { ok: false, status: 200, reason: '返回内容是网页（HTML），不是订阅', nodes: [], protocols: {}, filteredCount: 0 }
  else if (!remote.nodes.length) r = { ok: false, status: 200, reason: '解析出 0 个节点', nodes: [], protocols: {}, filteredCount: 0 }
  else {
    let fre: RegExp | null = null
    try {
      fre = filter ? new RegExp(filter) : null
    } catch {
      return { ok: false, reason: 'filter 不是合法正则', nodes: [], protocols: {}, filteredCount: 0 }
    }
    const kept = fre ? remote.nodes.filter((n) => fre!.test(n.name)) : remote.nodes
    const protocols: Record<string, number> = {}
    for (const n of kept) protocols[n.type] = (protocols[n.type] ?? 0) + 1
    r = kept.length
      ? { ok: true, status: 200, nodes: remote.nodes, protocols, filteredCount: kept.length }
      : { ok: false, status: 200, reason: `解析出 ${remote.nodes.length} 个节点，但应用 filter 后剩 0 个`, nodes: remote.nodes, protocols, filteredCount: 0 }
  }
  probeCache.set(url, r)
  return r
}

export async function saveSubscription(v: number, sub: Subscription) {
  const d = reload()
  const old = d.working.subscriptions.find((x) => x.id === sub.id)
  const urlChanged = !old || old.url !== sub.url
  if (urlChanged) {
    const p = probeCache.get(sub.url)
    if (!p?.ok) throw new ApiError(422, '新地址还没有通过预检，请先点「测试」')
  }
  const id = old ? sub.id : uid('s')
  const ver = await mutate(v, (s, dd) => {
    const x = { ...clone(sub), id }
    const i = s.subscriptions.findIndex((y) => y.id === id)
    if (i >= 0) s.subscriptions[i] = x
    else s.subscriptions.push(x)
    if (urlChanged) {
      const p = probeCache.get(sub.url)!
      dd.staged[id] = { url: sub.url, nodes: p.nodes, filteredCount: p.filteredCount }
    }
  })
  return { version: ver, id }
}

export async function deleteSubscription(v: number, id: string) {
  const s0 = reload().working
  const refs = s0.groups.filter((g) => g.providers.includes(id)).map((g) => `分组「${g.name}」`)
  if (refs.length) throw new ApiError(422, `该订阅仍被 ${refs.join('、')} 引用，请先从分组中移除`)
  return mutate(v, (s, d) => {
    s.subscriptions = s.subscriptions.filter((x) => x.id !== id)
    s.nodeRegions = s.nodeRegions.filter((r) => r.subscriptionId !== id)
    delete d.staged[id]
  })
}

export async function refreshSubscription(id: string): Promise<{ ok: boolean; message: string }> {
  await sleep(900)
  const d = reload()
  const sub = appliedRevision(d).snapshot.subscriptions.find((x) => x.id === id)
  if (!sub) return { ok: false, message: '该订阅尚未应用' }
  const remote = remoteSubscription(sub.url)
  if ((remote.needProxy && !sub.viaGroup) || remote.status !== 200 || !remote.nodes.length) {
    d.providers[id] = { ...(d.providers[id] ?? { nodes: [] }), updatedAt: d.providers[id]?.updatedAt ?? 0, lastError: '拉取失败，继续使用缓存' }
    persist()
    return { ok: false, message: '拉取失败，内核继续使用本地缓存的旧节点' }
  }
  const before = (d.providers[id]?.nodes ?? []).map((n) => n.name).join()
  d.providers[id] = { ...(d.providers[id] ?? {}), nodes: remote.nodes, updatedAt: Date.now(), lastError: undefined }
  persist()
  const n = subscriptionNodes(d, appliedRevision(d).snapshot, id).length
  if (d.kernel === 'singbox') {
    return before === remote.nodes.map((x) => x.name).join()
      ? { ok: true, message: `管理服务已拉取：${n} 个节点，没有变化，无需重载内核` }
      : { ok: true, message: `管理服务已拉取：${n} 个节点有变化，已安排在空闲时段重载内核` }
  }
  return { ok: true, message: `已更新，${n} 个节点` }
}

export function providerInfo(id: string) {
  return reload().providers[id]
}

export function stagedInfo(id: string) {
  return reload().staged[id]
}

// ---------- 规则集 ----------
export function saveRuleSet(v: number, r: RuleSet) {
  return mutate(v, (s, d) => {
    const i = s.ruleSets.findIndex((x) => x.id === r.id)
    if (i >= 0) {
      const oldName = s.ruleSets[i].name
      s.ruleSets[i] = clone(r)
      if (oldName !== r.name) {
        for (const rule of s.rules) if (rule.type === 'RULE-SET' && rule.value === oldName) rule.value = r.name
        s.baseSettings.dns.domestic.ruleSets = s.baseSettings.dns.domestic.ruleSets.map((n) => (n === oldName ? r.name : n))
      }
    } else {
      const id = uid('r')
      s.ruleSets.push({ ...clone(r), id })
      if (r.kind === 'remote') d.ruleSetMeta[id] = { entries: RULESET_PRESETS.find((p) => p.name === r.name)?.entries ?? 0, updatedAt: 0 }
    }
  })
}

export async function deleteRuleSet(v: number, id: string) {
  const s0 = reload().working
  const rs = s0.ruleSets.find((x) => x.id === id)
  const n = s0.rules.filter((r) => r.type === 'RULE-SET' && r.value === rs?.name).length
  if (n) throw new ApiError(422, `该规则集仍被 ${n} 条规则引用，请先删除或修改这些规则`)
  if (rs && s0.baseSettings.dns.domestic.ruleSets.includes(rs.name)) throw new ApiError(422, '该规则集被「高级 › DNS › 国内域名判定」引用，请先在那里移除')
  return mutate(v, (s) => {
    s.ruleSets = s.ruleSets.filter((x) => x.id !== id)
  })
}

export function ruleSetMeta(id: string) {
  return reload().ruleSetMeta[id]
}

export async function refreshRuleSet(id: string) {
  await sleep(700)
  const d = reload()
  const m = d.ruleSetMeta[id] ?? { entries: 0, updatedAt: 0 }
  m.updatedAt = Date.now()
  if (!m.entries) m.entries = 500 + Math.floor(Math.random() * 3000)
  d.ruleSetMeta[id] = m
  persist()
}

// ---------- 通用设置 / 原始覆盖 ----------
export function putBaseSettings(v: number, b: BaseSettings) {
  return mutate(v, (s) => {
    s.baseSettings = clone(b)
  })
}

export function putRawOverride(v: number, kernel: KernelName, text: string) {
  return mutate(v, (s) => {
    s.rawOverrides[kernel] = text
  })
}

export function checkRawOverride(kernel: KernelName, text: string): ValidationError[] {
  const raw = { ...reload().working.rawOverrides, [kernel]: text }
  return checkOverrides(raw).filter((e) => e.entity === (kernel === 'mihomo' ? 'raw-mihomo' : 'raw-singbox'))
}

// ---------- 内核 ----------
export interface KernelInfo {
  active: KernelName
  version: string
  caps: Capabilities
}

export function getKernel(): KernelInfo {
  const k = reload().kernel
  return { active: k, version: kernelVersions[k], caps: CAPABILITIES[k] }
}

export function kernelCompat(target: KernelName): ValidationError[] {
  const d = reload()
  const snap = appliedRevision(d).snapshot
  return [...compatIssues(snap, target), ...kernelTest(snap, target, ctxFor(d, snap)).filter((e) => !compatIssues(snap, target).some((c) => c.message === e.message))]
}

/** 切换内核：用已应用版本为目标内核校验，通过后写 kernel.active 并重启内核 */
export async function switchKernel(target: KernelName, restart: () => Promise<void>): Promise<ValidationError[]> {
  await sleep(600)
  const issues = kernelCompat(target)
  if (issues.length) return issues
  await restart()
  const d = reload()
  d.kernel = target
  persist()
  return []
}

function ctxFor(d: DB, s: Snapshot): RenderCtx {
  return { nodesOf: (id) => subscriptionNodes(d, s, id) }
}

// ---------- 应用 / 丢弃 / 预览 ----------
export interface ApplyNotice {
  level: 'success' | 'warning' | 'error' | 'info'
  title: string
  detail?: string
  rollbackTo?: number
}

export interface ApplyResult {
  ok: boolean
  unchanged?: boolean
  errors: ValidationError[]
  revision?: Revision
  notices: ApplyNotice[]
}

let applying = false
let onReloadDrop: (() => void) | undefined
/** sing-box 重载会断开所有连接，由运行时模块注册回调 */
export function setReloadDropHandler(fn: () => void) {
  onReloadDrop = fn
}

export async function apply(message: string, onStep: (s: ApplyStep) => void, snapshotOverride?: Snapshot): Promise<ApplyResult> {
  if (applying) throw new ApiError(423, '正在应用中，请稍候')
  applying = true
  try {
    const d = reload()
    const snap = clone(snapshotOverride ?? d.working)
    const prev = appliedRevision(d)
    const hash = hashSnapshot(snap)
    if (hash === prev.snapshotHash) return { ok: true, unchanged: true, errors: [], notices: [] }
    onStep('render')
    await sleep(250)
    const errs = structuralCheck(snap)
    onStep('validate')
    await sleep(800)
    const kernel = d.kernel
    const kerr = kernelTest(snap, kernel, ctxFor(d, snap))
    if (errs.length || kerr.length) return { ok: false, errors: [...errs, ...kerr], notices: [] }
    onStep('write-cache')
    await sleep(200)
    const changedSubs = snap.subscriptions.filter((x) => {
      const old = prev.snapshot.subscriptions.find((y) => y.id === x.id)
      return x.enabled && (!old || old.url !== x.url || !old.enabled)
    })
    for (const x of changedSubs) {
      const st = d.staged[x.id]
      if (st && st.url === x.url) d.providers[x.id] = { nodes: st.nodes, updatedAt: Date.now() }
    }
    onStep('write')
    await sleep(200)
    onStep('reload')
    await sleep(kernel === 'singbox' ? 1400 : 600)
    if (kernel === 'singbox') onReloadDrop?.()
    onStep('record')
    await sleep(150)
    const rev: Revision = {
      id: Math.max(...d.revisions.map((r) => r.id)) + 1,
      createdAt: Date.now(),
      message: message || '更新配置',
      snapshot: snap,
      snapshotHash: hash,
      renderedYaml: renderConfig(snap, kernel, { mask: false, ctx: ctxFor(d, snap) }).text,
    }
    d.revisions.push(rev)
    d.state.appliedRevisionId = rev.id
    for (const x of prev.snapshot.subscriptions) if (!snap.subscriptions.some((y) => y.id === x.id)) delete d.providers[x.id]
    for (const x of prev.snapshot.ruleSets) if (!snap.ruleSets.some((y) => y.id === x.id)) delete d.ruleSetMeta[x.id]

    // 5.1 第 5、6 步：内核自己再拉一次，并核对节点数
    const notices: ApplyNotice[] = []
    if (kernel === 'singbox') notices.push({ level: 'info', title: 'sing-box 已重载', detail: 'sing-box 不支持热加载，重载时重建了入站（含 TUN），活动连接已断开并重新建立。' })
    for (const x of changedSubs) {
      const st = d.staged[x.id]
      const remote = remoteSubscription(x.url)
      const fre = x.filter ? new RegExp(x.filter) : null
      const kernelNodes = remote.nodes.filter((n) => !fre || fre.test(n.name))
      if (remote.needProxy && !x.viaGroup) {
        notices.push({ level: 'warning', title: `订阅「${x.name}」：内核拉取失败，当前使用的是预检内容`, detail: '节点可以正常使用，但之后的自动更新还会失败，请检查「经分组拉取」或地址。' })
      } else {
        d.providers[x.id] = { nodes: remote.nodes, updatedAt: Date.now(), userinfo: { upload: 0, download: 1.2e9, total: 200e9, expire: Math.floor((Date.now() + 30 * 86400_000) / 1000) } }
        const pre = st?.filteredCount ?? kernelNodes.length
        if (kernelNodes.length === 0) notices.push({ level: 'error', title: `订阅「${x.name}」：内核拿到 0 个节点`, detail: '可能是 filter 写错了，或者内核拉取到的内容有问题。', rollbackTo: prev.id })
        else if (kernelNodes.length !== pre) notices.push({ level: 'warning', title: `订阅「${x.name}」：预检 ${pre} 个 / 内核 ${kernelNodes.length} 个`, detail: '两次拉取之间订阅内容可能有变化，一般不影响使用。' })
        else notices.push({ level: 'success', title: `订阅「${x.name}」：${kernelNodes.length} 个节点，与预检一致` })
      }
      delete d.staged[x.id]
      if (x.id !== 's_air' && snap.groups.some((g) => g.auto && g.providers.includes(x.id))) {
        notices.push({ level: 'info', title: `订阅「${x.name}」地址已更换`, detail: '节点名可能已全部变化，建议到「分组」页重新探测出口地区。' })
      }
    }
    const touchedRuleSets = snap.ruleSets.filter((r) => r.kind === 'remote' && !prev.snapshot.ruleSets.some((y) => y.id === r.id))
    for (const r of touchedRuleSets) d.ruleSetMeta[r.id] = { entries: d.ruleSetMeta[r.id]?.entries || 800 + Math.floor(Math.random() * 2000), updatedAt: Date.now() }
    persist()
    return { ok: true, errors: [], revision: rev, notices }
  } finally {
    applying = false
  }
}

export async function discard() {
  await sleep(150)
  const d = reload()
  d.working = clone(appliedRevision(d).snapshot)
  d.staged = {}
  d.state.workingVersion++
  persist()
}

export function setAutoApply(on: boolean) {
  const d = reload()
  d.state.autoApply = on
  persist()
}

export function listRevisions(): Revision[] {
  return clone(reload().revisions).reverse()
}

/** 回滚：快照载入工作副本后走一次应用 */
export async function restoreRevision(id: number, onStep: (s: ApplyStep) => void): Promise<ApplyResult> {
  const d = reload()
  const rev = d.revisions.find((r) => r.id === id)
  if (!rev) throw new ApiError(404, '版本不存在')
  const backup = clone(d.working)
  d.working = clone(rev.snapshot)
  d.staged = {}
  d.state.workingVersion++
  persist()
  const res = await apply(`回滚到 #${id}`, onStep)
  if (!res.ok) {
    const dd = reload()
    dd.working = backup
    dd.state.workingVersion++
    persist()
  }
  return res
}

export function renderPreview(s?: Snapshot, kernel?: KernelName) {
  const d = reload()
  const snap = s ?? d.working
  return renderConfig(snap, kernel ?? d.kernel, { mask: true, ctx: ctxFor(d, snap) })
}

/** 版本历史与内核无关，按当前内核渲染 */
export function revisionYaml(rev: Revision) {
  const d = reload()
  return renderConfig(rev.snapshot, d.kernel, { mask: true, ctx: ctxFor(d, rev.snapshot) }).text
}

// ---------- 规则命中测试（对正在运行的配置） ----------
export async function testRule(host: string, port: number): Promise<MatchResult | null> {
  await sleep(400)
  const d = reload()
  return matchHost(d, appliedRevision(d).snapshot, host, port)
}

// ---------- 出口地区探测 ----------
export async function probeRegions(v: number, subId: string, onProgress: (done: number, total: number, node: string, country: string) => void) {
  const d = reload()
  const s = d.working
  const sub = s.subscriptions.find((x) => x.id === subId)
  if (!sub) throw new ApiError(404, '订阅不存在')
  const nodes = subscriptionNodes(d, s, subId)
  const result: Record<string, string> = {}
  let done = 0
  for (const n of nodes) {
    await sleep(250 + Math.random() * 250)
    const c = NODE_COUNTRY[n.name] ?? guessCountry(n.name)
    result[n.name] = c
    onProgress(++done, nodes.length, n.name, c)
  }
  const ver = await mutate(v, (snap) => {
    const now = Date.now()
    snap.nodeRegions = snap.nodeRegions.filter((r) => r.subscriptionId !== subId)
    for (const [name, c] of Object.entries(result)) if (c !== 'UNKNOWN') snap.nodeRegions.push({ subscriptionId: subId, nodeName: name, country: c, probedAt: now })
    regenerateRegionGroups(snap, subId)
  })
  return { version: ver, result }
}

function guessCountry(name: string): string {
  for (const [code, cn] of Object.entries(COUNTRY_NAME)) if (name.includes(cn)) return code
  return Math.random() < 0.15 ? 'UNKNOWN' : 'US'
}

const esc = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

export function regenerateRegionGroups(s: Snapshot, subId: string) {
  const sub = s.subscriptions.find((x) => x.id === subId)!
  const byCountry = new Map<string, string[]>()
  for (const r of s.nodeRegions.filter((x) => x.subscriptionId === subId)) {
    byCountry.set(r.country, [...(byCountry.get(r.country) ?? []), r.nodeName])
  }
  const existing = s.groups.filter((g) => g.auto && g.providers.length === 1 && g.providers[0] === subId)
  const keep = new Set<string>()
  let order = Math.max(0, ...s.groups.map((g) => g.order)) + 1
  for (const [c, names] of byCountry) {
    const name = `${sub.name}-${COUNTRY_NAME[c] ?? c}`
    const filter = `^(${names.map(esc).join('|')})$`
    const g = existing.find((x) => x.auto === 'region' && x.name === name)
    if (g) {
      g.filter = filter
      keep.add(g.id)
    } else {
      const id = uid('g')
      s.groups.push({ id, name, type: 'url-test', members: [], providers: [subId], filter, testUrl: 'https://www.gstatic.com/generate_204', testInterval: 300, tolerance: 50, order: order++, auto: 'region' })
      keep.add(id)
    }
  }
  const all = [...byCountry.values()].flat()
  const fb = existing.find((x) => x.auto === 'fallback')
  const exclude = all.length ? `^(${all.map(esc).join('|')})$` : undefined
  if (fb) {
    fb.excludeFilter = exclude
    keep.add(fb.id)
  } else {
    const id = uid('g')
    s.groups.push({ id, name: `${sub.name}-未分类`, type: 'select', members: [], providers: [subId], excludeFilter: exclude, order: order++, auto: 'fallback' })
    keep.add(id)
  }
  // 不再有节点的地区分组：没被引用就删掉
  for (const g of existing) {
    if (keep.has(g.id)) continue
    const refd = s.groups.some((x) => x.members.includes(g.id)) || s.rules.some((r) => r.target === g.id)
    if (!refd) s.groups = s.groups.filter((x) => x.id !== g.id)
  }
}

export function previewGroupNodes(g: Pick<Group, 'providers' | 'filter' | 'excludeFilter'>) {
  const d = reload()
  return groupProviderNodes(d, d.working, g)
}

export function previewSubscriptionNodes(subId: string) {
  const d = reload()
  return subscriptionNodes(d, d.working, subId)
}

// ---------- 配置导出（第 15 节） ----------
function newToken() {
  const a = new Uint8Array(24)
  crypto.getRandomValues(a)
  return btoa(String.fromCharCode(...a)).replace(/[+/=]/g, (c) => ({ '+': 'x', '/': 'y', '=': '' })[c] as string)
}

export function listExports(): ExportLink[] {
  return clone(reload().exports)
}

export async function createExport(name: string, includeTun: boolean): Promise<ExportLink> {
  await sleep(200)
  const d = reload()
  const e: ExportLink = { id: uid('e'), name, token: newToken(), includeTun, createdAt: Date.now(), lastFetchedAt: 0, fetchCount: 0, allowPublic: false, publicFetchCount: 0 }
  d.exports.push(e)
  persist()
  return clone(e)
}

export async function updateExport(id: string, patch: Partial<Pick<ExportLink, 'name' | 'includeTun' | 'allowPublic'>>) {
  await sleep(150)
  const d = reload()
  Object.assign(d.exports.find((x) => x.id === id)!, patch)
  persist()
}

export async function resetExportToken(id: string) {
  await sleep(150)
  const d = reload()
  const e = d.exports.find((x) => x.id === id)!
  e.token = newToken()
  e.lastFetchedAt = 0
  e.fetchCount = 0
  e.lastIp = undefined
  e.publicFetchCount = 0
  e.lastSource = undefined
  persist()
}

export async function deleteExport(id: string) {
  await sleep(150)
  const d = reload()
  d.exports = d.exports.filter((x) => x.id !== id)
  persist()
}

/** 客户端版配置：始终按 mihomo、以已应用版本渲染 */
export function exportYaml(includeTun: boolean, reveal: boolean): string {
  const d = reload()
  const rev = appliedRevision(d)
  return renderConfig(rev.snapshot, 'mihomo', { mask: !reveal, client: { includeTun, revision: rev.id } }).text
}

export function subUrl(token: string) {
  return `http://${location.hostname === '127.0.0.1' || location.hostname === 'localhost' ? '192.168.1.10' : location.hostname}:8080/sub/${token}`
}

// ---------- 公网访问（订阅端口 + 反向代理） ----------
export function getPublicAccess(): PublicAccess {
  return clone(reload().publicAccess)
}

export function validatePublicAccess(p: PublicAccess): string[] {
  const errs: string[] = []
  if (p.enabled) {
    if (!/^https:\/\/[a-z0-9.-]+(:\d+)?\/?$/i.test(p.baseUrl.trim())) errs.push('公网地址必须是 https:// 开头的域名，例如 https://sub.example.com')
  }
  if (!/^(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-f:]+\]):\d{1,5}$/i.test(p.listen.trim())) errs.push('订阅端口监听地址格式为 IP:端口，例如 127.0.0.1:8081')
  else if (/:8080$/.test(p.listen.trim())) errs.push('订阅端口不能和管理端口（8080）相同')
  for (const ip of p.trustedProxies) if (!/^[0-9a-f.:]+(\/\d+)?$/i.test(ip)) errs.push(`受信任的反向代理「${ip}」不是 IP 或网段`)
  return errs
}

export async function putPublicAccess(p: PublicAccess) {
  await sleep(200)
  const errs = validatePublicAccess(p)
  if (errs.length) throw new ApiError(422, errs[0])
  const d = reload()
  d.publicAccess = clone({ ...p, baseUrl: p.baseUrl.trim().replace(/\/$/, '') })
  persist()
}

/** demo：模拟从公网探测订阅端口是否可达 */
export async function testPublicAccess(): Promise<{ ok: boolean; message: string }> {
  await sleep(1200)
  const p = reload().publicAccess
  if (!p.enabled) return { ok: false, message: '公网访问未开启' }
  if (p.baseUrl.includes('unreachable')) return { ok: false, message: `从公网访问 ${p.baseUrl}/sub/<探测 token> 超时：检查反向代理是否运行、DNS 是否指向家里、端口映射或隧道是否正常` }
  return { ok: true, message: `从公网访问 ${p.baseUrl}/sub/<探测 token> 返回 404（符合预期：探测 token 不存在），反向代理到订阅端口的链路正常；访问 ${p.baseUrl}/ 也返回 404，管理界面没有暴露` }
}

export function publicSubUrl(token: string) {
  const p = reload().publicAccess
  return p.enabled && p.baseUrl ? `${p.baseUrl}/sub/${token}` : ''
}

// ---------- 登录 ----------
export async function login(password: string) {
  await sleep(300)
  if (password !== reload().password) throw new ApiError(401, '密码错误')
  sessionStorage.setItem('junction-session', '1')
}

export function logout() {
  sessionStorage.removeItem('junction-session')
}

export function isLoggedIn() {
  return sessionStorage.getItem('junction-session') === '1'
}

export function resetAll() {
  resetDemo()
}

export { maskUrl }
