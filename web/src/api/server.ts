/**
 * 已接入管理服务的接口。尚未接入的页面仍在用 ./index.ts 的演示实现，接入后从那里移到这里。
 */
import type { ApplyStep, BaseSettings, DiffItem, Group, Inbound, KernelName, ProbeResult, Rule, RuleSet, Snapshot, Subscription, ValidationError } from '../types'
import { markLoggedIn, readEvents, request, send, sendForm } from './http'

export { ApiError, isDesktop, isLoggedIn } from './http'

export interface StateInfo {
  workingVersion: number
  appliedRevisionId: number
  autoApply: boolean
  kernel: KernelName
  pending: DiffItem[]
  /** 部署方式能否建 TUN（docker 部署不能） */
  tunSupported: boolean
  /** 桌面版：没有导出、公网访问、内核在线更新和退出登录 */
  desktop: boolean
}

export interface KernelService {
  /** 监管者（systemd / s6）里的状态：active | reloading | inactive | failed | activating ... */
  activeState: string
  subState: string
  /** 被监管者自动拉起的次数 */
  restarts: number
}

export interface KernelInfo {
  active: KernelName
  version: string
  /** 内核 API 是否在响应（管理服务定时探测的结论，连续失败才变为 false） */
  running: boolean
  /** 最近一次状态变化的时间（毫秒时间戳）；没有响应时是第一次失败的时间 */
  since: number
  /** 连续探测失败的次数 */
  failures: number
  lastError?: string
  /** 没有响应时内核服务的状态；这个环境没有监管者或读不到时为空 */
  service?: KernelService | null
  /** 有没有监管内核的服务：内核不响应时能不能从网页重启 */
  controlled: boolean
  /** 要提醒的新稳定版（开了提醒、检查到新版本时才有） */
  newVersion?: string
  /** 最近一次自动重启（开了“无响应时自动重启”后才可能有） */
  autoRestart?: AutoRestartRecord | null
}

export interface AutoRestartRecord {
  at: number
  /** 重启前已经无响应多久（毫秒） */
  downMs: number
  ok: boolean
  message?: string
}

export interface WatchdogPolicy {
  enabled: boolean
  /** 判定为没有响应后再等多久才重启（15–1800 秒） */
  afterSeconds: number
  /** 两次自动重启的最短间隔（1–1440 分钟），间隔内只告警 */
  minIntervalMinutes: number
}

export const getWatchdogPolicy = () => request<{ policy: WatchdogPolicy; last?: AutoRestartRecord | null }>('GET', '/api/kernel/watchdog-policy')
/** 保存“无响应时自动重启”的策略；范围不对或这个环境没有监管者时返回 422。 */
export const putWatchdogPolicy = (p: WatchdogPolicy) => request<{ policy: WatchdogPolicy; last?: AutoRestartRecord | null }>('PUT', '/api/kernel/watchdog-policy', p)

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
  revision?: { id: number; createdAt: number; message: string; snapshotHash: string }
  notices: ApplyNotice[]
}

export async function login(password: string) {
  await request('POST', '/api/login', { password })
  markLoggedIn(true)
}

export async function logout() {
  try {
    await request('POST', '/api/logout')
  } finally {
    markLoggedIn(false)
  }
}

export const getState = () => request<StateInfo>('GET', '/api/state')
export const getWorking = () => request<{ version: number; snapshot: Snapshot }>('GET', '/api/working')
export const getKernel = () => request<KernelInfo>('GET', '/api/kernel')
/** 立即探测一次内核再返回状态（内核没有响应时的“重试”）。 */
export const checkKernel = () => request<KernelInfo>('POST', '/api/kernel/check')
/** 经监管内核的服务重启内核。内核已经不响应时用它：内核自带的重启要靠它的 API，那时调不通。 */
export const restartKernelBySupervisor = () => request<void>('POST', '/api/kernel/restart')

export async function setAutoApply(on: boolean) {
  await request('PUT', '/api/state/auto-apply', { on })
}

export async function discard(version: number) {
  return (await request<{ version: number }>('POST', '/api/discard', undefined, version)).version
}

export async function putRules(version: number, rules: Rule[]) {
  return (await request<{ version: number }>('PUT', '/api/rules', rules, version)).version
}

const newId = () => `rule_${crypto.getRandomValues(new Uint32Array(2)).reduce((s, n) => s + n.toString(36), '')}`

/** 在当前列表上新增或修改一条规则后整体提交；新规则默认插到 MATCH 之前。 */
export function withRule(rules: Rule[], rule: Rule, insertBeforeMatch = true): Rule[] {
  const list = [...rules].sort((a, b) => a.order - b.order)
  const i = list.findIndex((r) => r.id === rule.id)
  if (i >= 0) {
    list[i] = { ...rule }
    return list
  }
  const r = { ...rule, id: newId() }
  const match = list.findIndex((x) => x.type === 'MATCH')
  if (insertBeforeMatch && match >= 0 && r.type !== 'MATCH') list.splice(match, 0, r)
  else list.push(r)
  return list.map((x, n) => ({ ...x, order: n + 1 }))
}

export function withoutRules(rules: Rule[], ids: string[]): Rule[] {
  return [...rules]
    .sort((a, b) => a.order - b.order)
    .filter((r) => !ids.includes(r.id))
    .map((x, n) => ({ ...x, order: n + 1 }))
}

/** 应用：逐步回调进度，最后返回结果；正在应用中时抛出 423。 */
export async function apply(message: string, onStep: (s: ApplyStep) => void): Promise<ApplyResult> {
  return applyResult(await send('POST', '/api/apply', { message }), onStep)
}

async function applyResult(resp: Response, onStep: (s: ApplyStep) => void): Promise<ApplyResult> {
  let result: ApplyResult | undefined
  await readEvents(resp, (name, data) => {
    if (name === 'step') {
      const e = JSON.parse(data) as { step: ApplyStep; done: boolean }
      if (!e.done) onStep(e.step)
    } else if (name === 'result') result = JSON.parse(data) as ApplyResult
  })
  if (!result) return { ok: false, errors: [{ entity: 'base', message: '与管理服务的连接中断，结果未知：请刷新页面查看是否已应用' }], notices: [] }
  return result
}

// ---------- 规则命中测试 ----------
export type RuleTestState = 'connected' | 'rejected' | 'failed'

export interface RuleTestResult {
  state: RuleTestState
  /** 内核的规则类型名，如 DomainSuffix；没有经过规则（全局、直连模式）时为空 */
  rule: string
  payload: string
  /** 出口在前，最外层分组在后 */
  chains: string[]
  /** 连接失败的原因 */
  error?: string
  /** 对应已应用配置里的哪条规则（按顺序的第一条）；对不上或没有经过规则时为空 */
  matched?: { id: string; order: number; type: Rule['type']; value: string; target: string } | null
}

/** 规则命中测试：经内核的代理端口对目标发起一次连接，读出命中的规则和出口。测的是内核当前运行的配置。 */
export const testRule = (host: string, port: number) => request<RuleTestResult>('POST', '/api/rules/test', { host, port })

/** 解析命中测试的输入（域名或 IP，可带 :端口，不填按 443）；不合法时返回给用户看的原因。 */
export function parseRuleTarget(input: string): { host: string; port: number } | string {
  const text = input.trim()
  if (!text) return '请输入要测试的域名或 IP'
  if (text.includes('://') || /[\s/]/.test(text)) return '只填域名或 IP，不要带 http:// 和路径'
  let host: string
  let port = 443
  if (text.startsWith('[')) {
    // [IPv6] 或 [IPv6]:端口
    const m = /^\[([^\]]+)\](?::(\d+))?$/.exec(text)
    if (!m) return 'IPv6 地址请用方括号括起来，例如 [2001:db8::1]:443'
    host = m[1]
    if (m[2]) port = Number(m[2])
  } else if (text.split(':').length > 2) {
    host = text // 不带方括号的 IPv6：整段是地址，没法再带端口
  } else {
    const i = text.indexOf(':')
    host = i < 0 ? text : text.slice(0, i)
    if (i >= 0) {
      const raw = text.slice(i + 1)
      if (!/^\d+$/.test(raw)) return '端口应为数字'
      port = Number(raw)
    }
  }
  if (!host) return '请输入要测试的域名或 IP'
  if (!Number.isInteger(port) || port < 1 || port > 65535) return '端口应在 1–65535 之间'
  return { host, port }
}

// ---------- 出口地区探测 ----------
export interface ProbeNodeResult {
  name: string
  /** ISO 两位代码；没探测到时为空 */
  country: string
  /** 地区的中文名；没探测到时是“未知” */
  region: string
  /** 没探测到时的原因 */
  error?: string
}

export interface ProbeReport {
  /** 本次新建或更新的地区分组和兜底分组 */
  groups?: string[] | null
  /** 没探测到地区的节点 */
  unknown?: string[] | null
  /** 需要用户处理的问题（比如分组名被占用） */
  issues?: string[] | null
}

export interface ProbeOutcome {
  ok: boolean
  /** 写入后的工作副本版本号 */
  version?: number
  report?: ProbeReport
  /** conflict：探测期间配置被改了；nothing：一个节点都没探测到 */
  code?: string
  message?: string
}

/** 出口地区探测：经订阅里的每个节点请求探测地址，读出出口所在的国家，把结果和生成的地区分组写进工作副本（未应用）。
 *  onStart 告诉节点总数，每探测完一个节点调一次 onNode，最后返回结果。 */
export async function probeRegions(version: number, subscriptionId: string, onStart: (total: number) => void, onNode: (r: ProbeNodeResult) => void): Promise<ProbeOutcome> {
  let result: ProbeOutcome | undefined
  await readEvents(await send('POST', '/api/probe-regions', { subscriptionId }, version), (name, data) => {
    if (name === 'start') onStart((JSON.parse(data) as { total: number }).total)
    else if (name === 'node') onNode(JSON.parse(data) as ProbeNodeResult)
    else if (name === 'result') result = JSON.parse(data) as ProbeOutcome
  })
  if (!result) return { ok: false, code: 'interrupted', message: '与管理服务的连接中断，结果未知：请刷新页面查看' }
  return result
}

// ---------- 备份 ----------
/** 备份文件名：取响应头 Content-Disposition 里的，没有就用默认的。 */
export function backupFilename(disposition: string | null): string {
  return /filename="([^"]+)"/.exec(disposition ?? '')?.[1] ?? 'junction-backup.db'
}

/** 下载备份：全部配置、历史版本和未应用的修改，不含登录密码和内核 secret（这两项属于本机）。返回文件名。 */
export async function downloadBackup(): Promise<string> {
  const resp = await send('GET', '/api/backup')
  const name = backupFilename(resp.headers.get('Content-Disposition'))
  const url = URL.createObjectURL(await resp.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  return name
}

/** 导入备份。以事件流推送步骤进度，最后返回结果；不是 Junction 的备份、或备份里的配置在当前内核上用不了时抛 422，这时什么都没改。 */
export async function restoreBackup(file: File, onStep: (s: ApplyStep) => void): Promise<ApplyResult> {
  const form = new FormData()
  form.append('file', file)
  return applyResult(await sendForm('/api/backup/restore', form), onStep)
}

// ---------- 内核版本 ----------
export interface InstalledKernel {
  version: string
  current: boolean
  size: number
  modTime: string
}

export interface KernelVersion {
  tag: string
  prerelease: boolean
  publishedAt: string
  notes: string
  /** 本平台对应的发布文件；官方没有发布这个平台的文件时为空 */
  asset?: { name: string; url: string; digest: string; size: number } | null
  installed: boolean
  /** 比正在运行的版本新 */
  newer: boolean
  /** 能不能装到这台机器上；不能时看 reason */
  installable: boolean
  reason?: string
}

export interface KernelVersions {
  kernel: KernelName
  /** 内核报上来的版本；内核没响应时为空 */
  running: string
  /** current 链接指向的版本（下次启动用的） */
  current: string
  installed: InstalledKernel[]
  available: KernelVersion[]
  /** 发布信息是什么时候取回来的（毫秒时间戳）；没取到过时不带 */
  checkedAt?: number
  /** 取不到可用版本或读不到安装目录时的原因；已安装的部分照常返回 */
  error?: string
}

/** 一个内核的可用版本和本机已安装的版本。refresh 为 true 时不用缓存、重新向 GitHub 取。 */
export function getKernelVersions(kernel: KernelName, opts: { prerelease?: boolean; refresh?: boolean } = {}) {
  const q = new URLSearchParams({ kernel, prerelease: opts.prerelease ? '1' : '0' })
  if (opts.refresh) q.set('refresh', '1')
  return request<KernelVersions>('GET', `/api/kernel/versions?${q}`)
}

// ---------- 出口地区自动探测 ----------
export interface ProbePolicy {
  /** 订阅地址变了、应用成功后自动探测这个订阅（只对探测过的订阅） */
  onUrlChange: boolean
  /** 每天定时探测所有探测过的订阅 */
  daily: boolean
  /** 每天几点（服务器时间 HH:MM） */
  dailyTime: string
}

export const getProbePolicy = () => request<ProbePolicy>('GET', '/api/probe-policy')
/** 保存自动探测的策略（立即生效，不经过草稿）；时间格式不对时返回 422。 */
export const putProbePolicy = (p: ProbePolicy) => request<ProbePolicy>('PUT', '/api/probe-policy', p)

// ---------- 内核在线更新 ----------
export type KernelUpdateStep = 'update' | 'restart' | 'health' | 'rollback'

export interface KernelUpdateEvent {
  step: KernelUpdateStep
  done: boolean
  /** 这一步没有通过，detail 是原因 */
  failed?: boolean
  detail?: string
}

export type KernelUpdateResult = 'updated' | 'rolled_back' | 'failed' | 'installed'

export interface KernelUpdateOutcome {
  ok: boolean
  result: KernelUpdateResult
  /** 新版本启动后不正常，已自动切回原来的版本 */
  rolledBack?: boolean
  /** 更新前 current 指向的版本 */
  from: string
  to: string
  /** 更新服务出错的步骤（download、check 等） */
  step?: string
  message?: string
}

export interface KernelUpdateRecord {
  id: number
  createdAt: number
  kernel: KernelName
  from: string
  to: string
  result: KernelUpdateResult
  message: string
  durationMs: number
  /** 手动还是自动更新 */
  source: 'manual' | 'auto'
}

async function kernelUpdateResult(resp: Response, onStep: (e: KernelUpdateEvent) => void): Promise<KernelUpdateOutcome> {
  let result: KernelUpdateOutcome | undefined
  await readEvents(resp, (name, data) => {
    if (name === 'step') onStep(JSON.parse(data) as KernelUpdateEvent)
    else if (name === 'result') result = JSON.parse(data) as KernelUpdateOutcome
  })
  return result ?? { ok: false, result: 'failed', from: '', to: '', message: '与管理服务的连接中断，结果未知：请稍后刷新页面，看内核版本和更新历史' }
}

/** 把内核更新到某个发布版本：逐步回调进度，最后返回结果；已经有一次更新在跑时抛出 423。 */
export async function updateKernel(kernel: KernelName, version: string, onStep: (e: KernelUpdateEvent) => void): Promise<KernelUpdateOutcome> {
  return kernelUpdateResult(await send('POST', '/api/kernel/update', { kernel, version }), onStep)
}

/** 切回一个已安装的版本（不用下载），流程与更新相同。 */
export async function rollbackKernel(kernel: KernelName, version: string, onStep: (e: KernelUpdateEvent) => void): Promise<KernelUpdateOutcome> {
  return kernelUpdateResult(await send('POST', '/api/kernel/rollback', { kernel, version }), onStep)
}

export interface UpdatePolicy {
  /** 有新稳定版时提醒 */
  notify: boolean
  /** 在空闲时段自动更新到最新稳定版 */
  auto: boolean
  /** 空闲时段（服务器时间 HH:MM），结束早于开始表示跨午夜 */
  windowStart: string
  windowEnd: string
  /** 活动连接数低于它才算空闲 */
  maxConnections: number
  /** 只经内核的代理端口下载（手动更新也用） */
  viaProxy: boolean
}

export interface UpdatePolicyStatus {
  checkedAt?: number
  /** 比正在用的新的最新稳定版 */
  latest?: string
  checkError?: string
  /** 开了自动更新、有新版本，但还没更新的原因 */
  waiting?: string
}

export interface UpdatePolicyInfo {
  policy: UpdatePolicy
  status: UpdatePolicyStatus
  /** 服务器的时区，空闲时段按它算 */
  timezone: string
}

export const getUpdatePolicy = () => request<UpdatePolicyInfo>('GET', '/api/kernel/update-policy')
/** 保存更新策略；服务端会立即按新策略检查一轮。时间格式不对等返回 422。 */
export const putUpdatePolicy = (p: UpdatePolicy) => request<UpdatePolicyInfo>('PUT', '/api/kernel/update-policy', p)

/** 最近的内核更新历史，新的在前。 */
export const getKernelUpdates = () => request<KernelUpdateRecord[]>('GET', '/api/kernel/update-history')

// ---------- 历史 ----------
export interface RevisionInfo {
  id: number
  createdAt: number
  message: string
  kernel: KernelName
}

export interface RevisionDetail extends RevisionInfo {
  counts: { rules: number; groups: number; subscriptions: number }
  /** 打码后的完整配置 */
  config: string
}

export const listRevisions = () => request<RevisionInfo[]>('GET', '/api/revisions')
export const getRevision = (id: number) => request<RevisionDetail>('GET', `/api/revisions/${id}`)
/** 从 base 到该版本的条目差异；不传 base 时与空配置比较。 */
export const revisionDiff = (id: number, base?: number) => request<DiffItem[]>('GET', `/api/revisions/${id}/diff${base ? `?base=${base}` : ''}`)

/** 回滚：把该版本载入草稿并应用，生成新版本；失败时服务端恢复原草稿。 */
export async function restoreRevision(version: number, id: number, onStep: (s: ApplyStep) => void): Promise<ApplyResult> {
  return applyResult(await send('POST', `/api/revisions/${id}/restore`, undefined, version), onStep)
}

// ---------- 分组 ----------
/** 新建（没有 id）或修改分组；新建时返回服务端生成的 id。 */
export async function saveGroup(version: number, g: Group): Promise<{ version: number; id: string }> {
  if (g.id) {
    const r = await request<{ version: number }>('PUT', `/api/groups/${encodeURIComponent(g.id)}`, g, version)
    return { version: r.version, id: g.id }
  }
  return request<{ version: number; id: string }>('POST', '/api/groups', g, version)
}

export async function reorderGroups(version: number, ids: string[]) {
  return (await request<{ version: number }>('PUT', '/api/groups/order', ids, version)).version
}

export async function deleteGroup(version: number, id: string) {
  return (await request<{ version: number }>('DELETE', `/api/groups/${encodeURIComponent(id)}`, undefined, version)).version
}

/** 引用了该分组的地方（页面上显示“被引用 N 处”；删除时以服务端检查为准）。 */
export function groupReferences(s: Snapshot, id: string): string[] {
  const refs: string[] = []
  for (const g of s.groups) if (g.members.includes(id)) refs.push(`分组「${g.name}」`)
  for (const r of s.rules) if (r.target === id) refs.push(`规则 ${r.type}${r.value ? ',' + r.value : ''}`)
  for (const x of s.subscriptions) {
    if (x.viaGroup === id) refs.push(`订阅「${x.name}」的拉取分组`)
    if (x.dialerGroup === id) refs.push(`订阅「${x.name}」的前置代理`)
  }
  for (const x of s.ruleSets) if (x.viaGroup === id) refs.push(`规则集「${x.name}」的拉取分组`)
  return refs
}

/** 分组（含逐层的子分组）是否用到了订阅的节点；用作前置代理会形成循环。 */
export function groupUsesSub(s: Pick<Snapshot, 'groups'>, groupId: string, subId: string): boolean {
  const seen = new Set<string>()
  const walk = (id: string): boolean => {
    if (seen.has(id)) return false
    seen.add(id)
    const g = s.groups.find((x) => x.id === id)
    return !!g && (g.providers.includes(subId) || g.members.some(walk))
  }
  return walk(groupId)
}

// ---------- 订阅 ----------
/** 打码后的手动订阅内容；原样提交表示不修改。 */
export const MASKED = '******'

/** 按来源整理要提交的订阅：手动订阅不带地址、更新间隔和拉取分组，远程订阅不带内容。 */
export function subscriptionPayload(s: Subscription): Subscription {
  if (s.kind === 'manual') return { ...s, url: '', interval: 0, viaGroup: undefined }
  return { ...s, kind: undefined, content: undefined }
}

/** 预检：已有订阅只改其他字段时传 id（地址打码），服务端用存着的真实地址；手动订阅只解析内容、不联网。 */
export function testSubscription(body: { id?: string; url?: string; filter?: string; viaGroup?: string; kind?: 'manual'; content?: string }) {
  return request<ProbeResult>('POST', '/api/subscriptions/test', body)
}

export async function saveSubscription(version: number, sub: Subscription): Promise<{ version: number; id: string }> {
  const s = subscriptionPayload(sub)
  if (s.id) {
    const r = await request<{ version: number }>('PUT', `/api/subscriptions/${encodeURIComponent(s.id)}`, s, version)
    return { version: r.version, id: s.id }
  }
  return request<{ version: number; id: string }>('POST', '/api/subscriptions', s, version)
}

export async function deleteSubscription(version: number, id: string) {
  return (await request<{ version: number }>('DELETE', `/api/subscriptions/${encodeURIComponent(id)}`, undefined, version)).version
}

/** 真实地址和手动订阅的内容；页面先二次确认再调用。 */
export const revealSubscription = (id: string) => request<{ url: string; content: string }>('GET', `/api/subscriptions/${encodeURIComponent(id)}/url`)

export interface SubscriptionStatus {
  pending?: 'new' | 'url' | 'content'
  kernel?: { nodes: number; updatedAt: number; upload: number; download: number; total: number; expire: number }
  staged?: { filteredCount: number; fetchedAt: number }
}

export const subscriptionStatus = () =>
  request<{ subscriptions: Record<string, SubscriptionStatus>; kernelError: string }>('GET', '/api/subscriptions/status')

export const refreshSubscription = (id: string) =>
  request<{ ok: boolean; message: string }>('POST', `/api/subscriptions/${encodeURIComponent(id)}/refresh`)

/** 分组节点预览：按订阅内容（待应用的预检内容优先）和分组的 filter 计算；missing 是还没有内容的订阅。 */
export const previewGroupNodes = (g: Pick<Group, 'providers' | 'filter' | 'excludeFilter'>) =>
  request<{ nodes: { name: string; type: string; subscription: string }[]; missing: string[] }>('POST', '/api/groups/preview', g)

// ---------- 规则集 ----------
export async function saveRuleSet(version: number, r: RuleSet): Promise<{ version: number; id: string }> {
  if (r.id) {
    const res = await request<{ version: number }>('PUT', `/api/rulesets/${encodeURIComponent(r.id)}`, r, version)
    return { version: res.version, id: r.id }
  }
  return request<{ version: number; id: string }>('POST', '/api/rulesets', r, version)
}

export async function deleteRuleSet(version: number, id: string) {
  return (await request<{ version: number }>('DELETE', `/api/rulesets/${encodeURIComponent(id)}`, undefined, version)).version
}

/** 已应用的规则集在内核里的条目数和更新时间；applied 是已应用的规则集 ID。 */
export const ruleSetStatus = () =>
  request<{ ruleSets: Record<string, { rules: number; updatedAt: number }>; applied: string[]; kernelError: string }>('GET', '/api/rulesets/status')

export const refreshRuleSet = (id: string) => request<{ ok: boolean; message: string }>('POST', `/api/rulesets/${encodeURIComponent(id)}/refresh`)

// ---------- 通用设置 / 原始覆盖 / 预览 ----------
export async function putBaseSettings(version: number, b: BaseSettings) {
  return (await request<{ version: number }>('PUT', '/api/base-settings', b, version)).version
}

export async function putRawOverride(version: number, kernel: KernelName, text: string) {
  return (await request<{ version: number }>('PUT', `/api/raw-overrides/${kernel}`, { text }, version)).version
}

/** 用尚未保存的通用设置 / 原始覆盖渲染预览（打码），并返回这两部分的检查结果。 */
export const previewDraft = (baseSettings: BaseSettings, rawOverrides: Snapshot['rawOverrides']) =>
  request<{ kernel: KernelName; config: string; errors: ValidationError[] }>('POST', '/api/preview', { baseSettings, rawOverrides })

/** 已应用版本的快照（打码）；还没应用过时 404。 */
export const getApplied = () => request<{ revisionId: number; snapshot: Snapshot }>('GET', '/api/applied')

// ---------- 入站 ----------
/** 新建时服务端生成密钥；修改时 password 传打码值表示不改 */
export async function saveInbound(version: number, x: Inbound): Promise<{ version: number; id: string }> {
  if (x.id) {
    const r = await request<{ version: number }>('PUT', `/api/inbounds/${encodeURIComponent(x.id)}`, x, version)
    return { version: r.version, id: x.id }
  }
  return request<{ version: number; id: string }>('POST', '/api/inbounds', x, version)
}

export async function deleteInbound(version: number, id: string) {
  return (await request<{ version: number }>('DELETE', `/api/inbounds/${encodeURIComponent(id)}`, undefined, version)).version
}

export async function resetInboundKey(version: number, id: string) {
  return (await request<{ version: number }>('POST', `/api/inbounds/${encodeURIComponent(id)}/reset-key`, undefined, version)).version
}

export interface InboundShare {
  /** 带完整密钥的分享链接 */
  link: string
  password: string
  /** 已按当前设置应用；否则要先应用才连得上 */
  applied: boolean
}

/** 带完整密钥：页面上二次确认后才调用 */
export const shareInbound = (id: string) => request<InboundShare>('GET', `/api/inbounds/${encodeURIComponent(id)}/share`)

export const getInboundSettings = () => request<{ host: string }>('GET', '/api/inbound-settings')
export const putInboundSettings = (host: string) => request<{ host: string }>('PUT', '/api/inbound-settings', { host })

export * from './exports'

// ---------- 快捷开关（概览页） ----------
/** 生成只改 TUN 的版本并立即应用；有未应用的修改时管理服务拒绝（409 pending）。 */
export const setTUN = (enabled: boolean) => send('PUT', '/api/tun', { enabled })

/** TUN 开关不能用的原因；空串表示可以切换。 */
export function tunLockReason(s: { tunSupported: boolean; pending: number; tun: boolean }): string {
  if (!s.tunSupported && !s.tun) return 'docker 部署不支持 TUN（透明代理），需要透明代理请改用 native 部署'
  if (s.pending) return `有 ${s.pending} 处修改未应用：先应用或放弃，再切换 TUN`
  return ''
}

export interface DesktopStatus {
  /** 已应用的配置开着 TUN */
  tun: boolean
  pending: boolean
  /** 用户想开系统代理 */
  systemProxy: boolean
  /** 系统代理实际指向的端口，0 表示没开 */
  systemProxyPort: number
}

/** 桌面版独有：系统代理状态。 */
export const getDesktop = () => request<DesktopStatus>('GET', '/api/desktop')
export const setSystemProxy = (enabled: boolean) => send('PUT', '/api/desktop/system-proxy', { enabled })

export * from './traffic'
