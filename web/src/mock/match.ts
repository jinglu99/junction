import type { Group, ProxyNode, Rule, Snapshot } from '../types'
import { BUILTINS } from '../types'
import type { DB } from './db'
import { groupName } from './render'
import { RULESET_SAMPLE } from './seed'
import { matchInline } from './inline'

function re(src?: string): RegExp | null {
  if (!src) return null
  try {
    return new RegExp(src)
  } catch {
    return null
  }
}

/** 订阅经 filter 后的节点 */
export function subscriptionNodes(d: DB, s: Snapshot, subId: string): ProxyNode[] {
  const sub = s.subscriptions.find((x) => x.id === subId)
  if (!sub || !sub.enabled) return []
  const staged = d.staged[subId]
  const raw = staged && staged.url === sub.url ? staged.nodes : (d.providers[subId]?.nodes ?? [])
  const f = re(sub.filter)
  return f ? raw.filter((n) => f.test(n.name)) : raw
}

/** 分组从订阅里匹配到的节点 */
export function groupProviderNodes(d: DB, s: Snapshot, g: Pick<Group, 'providers' | 'filter' | 'excludeFilter'>): ProxyNode[] {
  const inc = re(g.filter)
  const exc = re(g.excludeFilter)
  const out: ProxyNode[] = []
  for (const p of g.providers) {
    for (const n of subscriptionNodes(d, s, p)) {
      if (inc && !inc.test(n.name)) continue
      if (exc && exc.test(n.name)) continue
      out.push(n)
    }
  }
  return out
}

/** 分组的全部可选项：成员分组名 + 节点名 */
export function groupOptions(d: DB, s: Snapshot, g: Group): { id: string; name: string; kind: 'group' | 'builtin' | 'node'; type?: string }[] {
  const opts: { id: string; name: string; kind: 'group' | 'builtin' | 'node'; type?: string }[] = []
  for (const m of g.members) {
    if ((BUILTINS as string[]).includes(m)) opts.push({ id: m, name: m, kind: 'builtin' })
    else opts.push({ id: m, name: groupName(s, m), kind: 'group', type: s.groups.find((x) => x.id === m)?.type })
  }
  for (const n of groupProviderNodes(d, s, g)) opts.push({ id: n.name, name: n.name, kind: 'node', type: n.type })
  return opts
}

/** 节点的模拟延迟（稳定随机） */
export function nodeDelay(name: string, salt = 0): number {
  let h = salt
  for (const c of name) h = (h * 33 + c.charCodeAt(0)) >>> 0
  if (h % 17 === 0) return 0
  if (name.includes('剩余') || name.includes('到期')) return 0
  let base = 60
  if (/香港|HK/.test(name)) base = 40
  else if (/日本|JP|c71s3/.test(name)) base = 80
  else if (/新加坡|台湾/.test(name)) base = 95
  else if (/美国|US|c71s/.test(name)) base = 170
  return base + (h % 90)
}

/** 分组当前生效的选择 */
export function currentOf(d: DB, s: Snapshot, g: Group, salt = 0): string | undefined {
  const opts = groupOptions(d, s, g)
  if (!opts.length) return undefined
  if (g.type === 'select') {
    const sel = d.selections[g.id]
    return opts.find((o) => o.id === sel)?.id ?? opts[0].id
  }
  if (d.fixed[g.id] && opts.some((o) => o.id === d.fixed[g.id])) return d.fixed[g.id]
  if (g.type === 'url-test') {
    let best = opts[0]
    let bestD = Infinity
    for (const o of opts) {
      const dl = o.kind === 'node' ? nodeDelay(o.id, salt) : 120
      if (dl > 0 && dl < bestD) {
        best = o
        bestD = dl
      }
    }
    return best.id
  }
  if (g.type === 'fallback') return opts.find((o) => o.kind !== 'node' || nodeDelay(o.id, salt) > 0)?.id
  return opts[0].id
}

/** 沿分组选择解析出完整链路：[分组..., 节点] */
export function resolveChain(d: DB, s: Snapshot, target: string): string[] {
  const chain: string[] = []
  let cur = target
  for (let i = 0; i < 10; i++) {
    if ((BUILTINS as string[]).includes(cur)) {
      chain.push(cur)
      break
    }
    const g = s.groups.find((x) => x.id === cur)
    if (!g) {
      chain.push(cur)
      break
    }
    chain.push(g.name)
    const next = currentOf(d, s, g)
    if (!next) break
    cur = next
  }
  return chain
}

const CN_IP: Record<string, string> = {
  'baidu.com': '110.242.68.66',
  'qq.com': '183.3.226.35',
  'taobao.com': '140.205.94.189',
  'jd.com': '111.13.149.108',
  'zhihu.com': '118.89.204.198',
}

function hostMatchesSuffix(host: string, suffix: string) {
  return host === suffix || host.endsWith(`.${suffix}`)
}

function ipInCidr(ip: string, cidr: string): boolean {
  const [net, bitsS] = cidr.split('/')
  const bits = Number(bitsS)
  const toN = (x: string) => x.split('.').reduce((a, b) => (a << 8) + Number(b), 0) >>> 0
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || !/^\d+\.\d+\.\d+\.\d+$/.test(net)) return false
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0
  return (toN(ip) & mask) === (toN(net) & mask)
}

export interface MatchResult {
  rule: Rule
  index: number
  payload: string
  chain: string[]
  resolvedIp?: string
}

/** 模拟内核对 host:port 的规则匹配（demo 用；真实实现是经代理端口发起连接再读 /connections） */
export function matchHost(d: DB, s: Snapshot, host: string, port = 443): MatchResult | null {
  const h = host.trim().toLowerCase()
  const isIp = /^\d+\.\d+\.\d+\.\d+$/.test(h)
  const enabled = [...s.rules].sort((a, b) => a.order - b.order).filter((r) => r.enabled)
  let resolved: string | undefined = isIp ? h : undefined
  const resolve = () => {
    if (resolved) return resolved
    const k = Object.keys(CN_IP).find((x) => hostMatchesSuffix(h, x))
    resolved = k ? CN_IP[k] : `104.18.${h.length % 255}.${(h.charCodeAt(0) * 7) % 255}`
    return resolved
  }
  for (let i = 0; i < enabled.length; i++) {
    const r = enabled[i]
    let hit = false
    switch (r.type) {
      case 'DOMAIN':
        hit = !isIp && h === r.value.toLowerCase()
        break
      case 'DOMAIN-SUFFIX':
        hit = !isIp && hostMatchesSuffix(h, r.value.toLowerCase())
        break
      case 'DOMAIN-KEYWORD':
        hit = !isIp && h.includes(r.value.toLowerCase())
        break
      case 'DOMAIN-REGEX':
        hit = !isIp && !!re(r.value)?.test(h)
        break
      case 'GEOSITE': {
        const list = RULESET_SAMPLE[`geosite-${r.value.toLowerCase()}`] ?? []
        hit = !isIp && list.some((x) => hostMatchesSuffix(h, x))
        break
      }
      case 'RULE-SET': {
        const rs = s.ruleSets.find((x) => x.name === r.value)
        if (rs?.kind === 'inline') {
          hit = matchInline(rs.behavior, rs.entries ?? [], h, resolve, port, !r.noResolve)
          break
        }
        const list = RULESET_SAMPLE[r.value] ?? []
        if (rs?.behavior === 'ipcidr') {
          if (isIp || !r.noResolve) hit = list.some((c) => ipInCidr(isIp ? h : resolve(), c))
        } else hit = !isIp && list.some((x) => hostMatchesSuffix(h, x))
        break
      }
      case 'IP-CIDR':
        if (isIp || !r.noResolve) hit = ipInCidr(isIp ? h : resolve(), r.value)
        break
      case 'GEOIP':
        if (isIp || !r.noResolve) {
          const ip = isIp ? h : resolve()
          hit = r.value.toUpperCase() === 'CN' && (Object.values(CN_IP).includes(ip) || (RULESET_SAMPLE['geoip-cn'] ?? []).some((c) => ipInCidr(ip, c)))
        }
        break
      case 'DST-PORT':
        hit = r.value.split('/').some((p) => {
          const [a, b] = p.split('-').map(Number)
          return b ? port >= a && port <= b : port === a
        })
        break
      case 'MATCH':
        hit = true
        break
      default:
        hit = false
    }
    if (hit) return { rule: r, index: i, payload: r.value, chain: resolveChain(d, s, r.target), resolvedIp: resolved }
  }
  return null
}
