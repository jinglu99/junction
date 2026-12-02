/**
 * 已接入管理服务的接口。尚未接入的页面仍在用 ./index.ts 的演示实现，接入后从那里移到这里。
 */
import type { ApplyStep, DiffItem, KernelName, Rule, Snapshot, ValidationError } from '../types'
import { markLoggedIn, readEvents, request, send } from './http'

export { ApiError, isLoggedIn } from './http'

export interface StateInfo {
  workingVersion: number
  appliedRevisionId: number
  autoApply: boolean
  kernel: KernelName
  pending: DiffItem[]
}

export interface KernelInfo {
  active: KernelName
  version: string
  running: boolean
}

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
  const resp = await send('POST', '/api/apply', { message })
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
