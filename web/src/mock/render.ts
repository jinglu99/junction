import { parse as parseYaml, stringify as stringifyYaml } from 'yaml'
import type { BaseSettings, Capabilities, DiffItem, Group, GroupType, KernelName, ProxyNode, Rule, Snapshot, ValidationError } from '../types'
import { BUILTINS, IP_RULE_TYPES } from '../types'
import { inlineCount, toMihomoPayload, toSingboxRules, validateInline } from './inline'

export const MANAGED_KEYS = ['proxies', 'proxy-groups', 'proxy-providers', 'rules', 'rule-providers']
export const SINGBOX_MANAGED = ['outbounds', 'route.rules', 'route.rule_set', 'route.final']

export const CAPABILITIES: Record<KernelName, Capabilities> = {
  mihomo: {
    providers: true,
    hotReload: true,
    groupTypes: ['select', 'url-test', 'fallback', 'load-balance'],
    groupFilter: true,
    runtime: { providers: true, geoUpdate: true, dnsQuery: true },
  },
  singbox: {
    providers: false,
    hotReload: false,
    groupTypes: ['select', 'url-test'],
    groupFilter: false,
    runtime: { providers: false, geoUpdate: false, dnsQuery: false },
  },
}

export const KERNEL_LABEL: Record<KernelName, string> = { mihomo: 'mihomo', singbox: 'sing-box' }

/** 管理服务自身运行的 uid（demo 固定为 docker 模式的 10010），渲染时自动加入 exclude-uid */
export const MANAGER_UID = 10010
const excludeUids = (b: BaseSettings) => [MANAGER_UID, ...b.tun.excludeUid.filter((u) => u !== MANAGER_UID)]

export interface RenderCtx {
  /** 订阅经 filter 后的节点；sing-box 由管理服务拉取后展开进 outbounds */
  nodesOf?: (subId: string) => ProxyNode[]
}

/** 导出给客户端时的选项（第 15 节） */
export interface ClientProfile {
  includeTun: boolean
  revision: number
}

const CLIENT_DROP = ['external-controller', 'secret', 'bind-address', 'allow-lan', 'external-ui', 'external-controller-tls']

export function maskUrl(url: string): string {
  try {
    const u = new URL(url)
    const tail = url.slice(-4)
    return `${u.protocol}//${u.host}/****${tail}`
  } catch {
    return url.length > 8 ? `****${url.slice(-4)}` : '****'
  }
}

export function groupName(s: Snapshot, id: string): string {
  if ((BUILTINS as string[]).includes(id)) return id
  return s.groups.find((g) => g.id === id)?.name ?? `<缺失:${id}>`
}

export function subName(s: Snapshot, id: string): string {
  return s.subscriptions.find((x) => x.id === id)?.name ?? `<缺失:${id}>`
}

function q(v: string): string {
  if (v === '' || /[:#{}\[\],&*!|>'"%@`]|^\s|\s$/.test(v)) return `'${v.replace(/'/g, "''")}'`
  return v
}

export function ruleText(s: Snapshot, r: Rule): string {
  const target = groupName(s, r.target)
  if (r.type === 'MATCH') return `MATCH,${target}`
  const parts = [r.type, r.value, target]
  if (r.noResolve && IP_RULE_TYPES.includes(r.type)) parts.push('no-resolve')
  return parts.join(',')
}

export interface LineRef {
  line: number
  entity: ValidationError['entity']
  id: string
}

export interface RenderResult {
  text: string
  lines: LineRef[]
}

type Obj = Record<string, unknown>
const isObj = (v: unknown): v is Obj => !!v && typeof v === 'object' && !Array.isArray(v)

export function deepMerge(base: Obj, over: Obj): Obj {
  const out: Obj = { ...base }
  for (const [k, v] of Object.entries(over)) {
    if (k.startsWith('//')) continue
    out[k] = isObj(v) && isObj(out[k]) ? deepMerge(out[k] as Obj, v) : v
  }
  return out
}

function parseMihomoOverride(text: string): { obj: Obj; error?: string } {
  try {
    const v = parseYaml(text, { uniqueKeys: true })
    if (v == null) return { obj: {} }
    if (!isObj(v)) return { obj: {}, error: '原始覆盖必须是 YAML 映射（key: value）' }
    return { obj: v }
  } catch (e) {
    return { obj: {}, error: `YAML 解析失败：${(e as Error).message.split('\n')[0]}` }
  }
}

function parseSingboxOverride(text: string): { obj: Obj; error?: string } {
  if (!text.trim()) return { obj: {} }
  try {
    const v = JSON.parse(text)
    if (!isObj(v)) return { obj: {}, error: '原始覆盖必须是 JSON 对象' }
    return { obj: v }
  } catch (e) {
    return { obj: {}, error: `JSON 解析失败：${(e as Error).message}` }
  }
}

// ---------------- mihomo ----------------

function mihomoClientBase(b: BaseSettings, includeTun: boolean): Obj {
  const dns = { ...mihomoDns(b), listen: '127.0.0.1:1053' }
  return {
    'mixed-port': b.mixedPort,
    'allow-lan': false,
    mode: 'rule',
    'log-level': 'warning',
    ipv6: b.ipv6,
    profile: { 'store-selected': true },
    dns,
    ...(includeTun ? { tun: { enable: true, stack: 'mixed', 'auto-route': true, 'auto-detect-interface': true, 'dns-hijack': ['any:53', 'tcp://any:53'] } } : {}),
    sniffer: {
      enable: b.sniff,
      sniff: { HTTP: { ports: [80, '8080-8880'], 'override-destination': true }, TLS: { ports: [443, 8443] }, QUIC: { ports: [443, 8443] } },
    },
  }
}

function mihomoBase(b: BaseSettings, mask: boolean): Obj {
  return {
    'mixed-port': b.mixedPort,
    'allow-lan': b.allowLan,
    'bind-address': '*',
    mode: 'rule',
    'log-level': b.logLevel,
    ipv6: b.ipv6,
    'external-controller': '127.0.0.1:9090',
    secret: mask ? '******' : 'demo-secret',
    profile: { 'store-selected': true },
    dns: mihomoDns(b),
    tun: {
      enable: b.tun.enable,
      stack: b.tun.stack,
      'auto-route': b.tun.autoRoute,
      'auto-redirect': b.tun.autoRedirect,
      'auto-detect-interface': true,
      'dns-hijack': b.tun.dnsHijack,
      'exclude-uid': excludeUids(b),
    },
    sniffer: {
      enable: b.sniff,
      sniff: { HTTP: { ports: [80, '8080-8880'], 'override-destination': true }, TLS: { ports: [443, 8443] }, QUIC: { ports: [443, 8443] } },
    },
  }
}

function mihomoDns(b: BaseSettings): Obj {
  const d = b.dns
  const domesticKey = d.domestic.ruleSets.length ? `rule-set:${d.domestic.ruleSets.join(',')}` : ''
  const fakeIp = d.mode === 'fake-ip'
  return {
    enable: true,
    listen: d.listen,
    ipv6: b.ipv6,
    'enhanced-mode': d.mode,
    ...(fakeIp ? { 'fake-ip-range': d.fakeIpRange, 'fake-ip-filter': [...(d.domestic.realIp && domesticKey ? [domesticKey] : []), ...d.fakeIpFilter] } : {}),
    ...(d.preventLeak ? { 'respect-rules': true } : {}),
    'default-nameserver': d.bootstrapNameservers,
    'proxy-server-nameserver': d.bootstrapNameservers,
    nameserver: d.nameservers,
    ...(domesticKey && d.domestic.nameservers.length ? { 'nameserver-policy': { [domesticKey]: d.domestic.nameservers } } : {}),
  }
}

function renderMihomo(s: Snapshot, mask: boolean, client?: ClientProfile): RenderResult {
  const out: string[] = []
  const lines: LineRef[] = []
  const push = (text: string, ref?: Omit<LineRef, 'line'>) => {
    out.push(text)
    if (ref) lines.push({ ...ref, line: out.length })
  }
  let base: Obj
  if (client) {
    push(`# Junction 导出的客户端配置 · 来自版本 #${client.revision} · ${new Date().toLocaleString('zh-CN', { hour12: false })}`)
    push('# 适用于 mihomo 内核客户端（Clash Verge Rev / Clash Meta for Android / FlClash 等）')
    const over = { ...parseMihomoOverride(s.rawOverrides.mihomo).obj }
    for (const k of CLIENT_DROP) delete over[k]
    if (!client.includeTun) delete over.tun
    base = deepMerge(mihomoClientBase(s.baseSettings, client.includeTun), over)
  } else {
    push('# 由 Junction 管理服务生成，请勿手动修改（内核：mihomo）')
    base = deepMerge(mihomoBase(s.baseSettings, mask), parseMihomoOverride(s.rawOverrides.mihomo).obj)
  }
  for (const l of stringifyYaml(base, { lineWidth: 0, flowCollectionPadding: false, aliasDuplicateObjects: false }).replace(/\s+$/, '').split('\n')) push(l)
  push('')

  const subs = s.subscriptions.filter((x) => x.enabled)
  if (subs.length) {
    push('proxy-providers:')
    for (const p of subs) {
      push(`  ${q(p.name)}:`, { entity: 'subscription', id: p.id })
      push('    type: http')
      push(`    url: ${q(mask ? maskUrl(p.url) : p.url)}`)
      push(`    path: ./providers/proxy/${p.id}.yaml`)
      push(`    interval: ${p.interval}`)
      if (p.filter) push(`    filter: ${q(p.filter)}`)
      if (p.viaGroup) push(`    proxy: ${q(groupName(s, p.viaGroup))}`)
      push('    health-check: { enable: true, url: https://www.gstatic.com/generate_204, interval: 600 }')
    }
    push('')
  }

  const groups = [...s.groups].sort((a, b) => a.order - b.order)
  if (groups.length) {
    push('proxy-groups:')
    for (const g of groups) {
      push(`  - name: ${q(g.name)}`, { entity: 'group', id: g.id })
      push(`    type: ${g.type}`)
      if (g.members.length) push(`    proxies: [${g.members.map((m) => q(groupName(s, m))).join(', ')}]`)
      const use = g.providers.filter((id) => subs.some((x) => x.id === id))
      if (use.length) push(`    use: [${use.map((id) => q(subName(s, id))).join(', ')}]`)
      if (g.filter) push(`    filter: ${q(g.filter)}`)
      if (g.excludeFilter) push(`    exclude-filter: ${q(g.excludeFilter)}`)
      if (g.type !== 'select') {
        push(`    url: ${g.testUrl || 'https://www.gstatic.com/generate_204'}`)
        push(`    interval: ${g.testInterval ?? 300}`)
        if (g.type === 'url-test') push(`    tolerance: ${g.tolerance ?? 50}`)
      }
    }
    push('')
  }

  if (s.ruleSets.length) {
    push('rule-providers:')
    for (const r of s.ruleSets) {
      const src = r.sources.mihomo
      push(`  ${q(r.name)}:`, { entity: 'ruleset', id: r.id })
      if (r.kind === 'inline') {
        push('    type: inline')
        push(`    behavior: ${r.behavior}`)
        push('    payload:')
        for (const x of toMihomoPayload(r.behavior, r.entries ?? [])) push(`      - ${q(x)}`)
        continue
      }
      if (!src) {
        push('    # 缺少 mihomo 地址')
        continue
      }
      const ext = src.format === 'mrs' ? 'mrs' : src.format === 'yaml' ? 'yaml' : 'txt'
      push('    type: http')
      push(`    behavior: ${r.behavior}`)
      push(`    format: ${src.format}`)
      push(`    url: ${src.url}`)
      push(`    path: ./providers/rule/${r.id}.${ext}`)
      push(`    interval: ${r.interval}`)
      if (r.viaGroup) push(`    proxy: ${q(groupName(s, r.viaGroup))}`)
    }
    push('')
  }

  push('rules:')
  for (const r of [...s.rules].sort((a, b) => a.order - b.order)) {
    if (!r.enabled) continue
    push(`  - ${ruleText(s, r)}${r.note ? `  # ${r.note}` : ''}`, { entity: 'rule', id: r.id })
  }
  return { text: out.join('\n') + '\n', lines }
}

// ---------------- sing-box ----------------

const SB_PROTO: Record<string, string> = { ss: 'shadowsocks', vmess: 'vmess', vless: 'vless', trojan: 'trojan', hysteria2: 'hysteria2', tuic: 'tuic' }

function sbDuration(sec: number) {
  return sec % 86400 === 0 ? `${sec / 86400}d` : sec % 3600 === 0 ? `${sec / 3600}h` : sec % 60 === 0 ? `${sec / 60}m` : `${sec}s`
}

function re(src?: string): RegExp | null {
  if (!src) return null
  try {
    return new RegExp(src)
  } catch {
    return null
  }
}

function expandGroupNodes(g: Group, ctx: RenderCtx): ProxyNode[] {
  const inc = re(g.filter)
  const exc = re(g.excludeFilter)
  const out: ProxyNode[] = []
  for (const p of g.providers) for (const n of ctx.nodesOf?.(p) ?? []) if ((!inc || inc.test(n.name)) && (!exc || !exc.test(n.name))) out.push(n)
  return out
}

function sbRule(s: Snapshot, r: Rule): Obj | null {
  const target = (BUILTINS as string[]).includes(r.target) ? r.target : groupName(s, r.target)
  const act: Obj = target === 'REJECT' ? { action: 'reject' } : { outbound: target }
  switch (r.type) {
    case 'DOMAIN':
      return { domain: [r.value], ...act }
    case 'DOMAIN-SUFFIX':
      return { domain_suffix: [r.value], ...act }
    case 'DOMAIN-KEYWORD':
      return { domain_keyword: [r.value], ...act }
    case 'DOMAIN-REGEX':
      return { domain_regex: [r.value], ...act }
    case 'IP-CIDR':
    case 'IP-CIDR6':
      return { ip_cidr: [r.value], ...act }
    case 'SRC-IP-CIDR':
      return { source_ip_cidr: [r.value], ...act }
    case 'DST-PORT':
      return r.value.includes('-') ? { port_range: [r.value.replace('-', ':')], ...act } : { port: [Number(r.value)], ...act }
    case 'PROCESS-NAME':
      return { process_name: [r.value], ...act }
    case 'RULE-SET':
      return { rule_set: [r.value], ...act }
    case 'GEOIP':
      return { rule_set: [`geoip-${r.value.toLowerCase()}`], ...act }
    case 'GEOSITE':
      return { rule_set: [`geosite-${r.value.toLowerCase()}`], ...act }
    default:
      return null
  }
}

function dohServer(u: string, tag: string, extra: Obj = {}): Obj {
  try {
    const url = new URL(u)
    return { type: url.protocol === 'https:' ? 'https' : 'udp', tag, server: url.host || u, domain_resolver: 'bootstrap', ...extra }
  } catch {
    return { type: 'udp', tag, server: u, ...extra }
  }
}

function singboxDns(b: BaseSettings, proxyGroup: string): Obj {
  const d = b.dns
  const fakeIp = d.mode === 'fake-ip'
  const servers: Obj[] = [
    dohServer(d.nameservers[0] ?? 'https://1.1.1.1/dns-query', 'remote', d.preventLeak ? { detour: proxyGroup } : {}),
    dohServer(d.domestic.nameservers[0] ?? 'https://dns.alidns.com/dns-query', 'domestic'),
    { type: 'udp', tag: 'bootstrap', server: d.bootstrapNameservers[0] ?? '223.5.5.5' },
    ...(fakeIp ? [{ type: 'fakeip', tag: 'fakeip', inet4_range: d.fakeIpRange }] : []),
  ]
  const rules: Obj[] = []
  const domestic = d.domestic.ruleSets.length ? { rule_set: d.domestic.ruleSets, server: 'domestic' } : null
  if (domestic && (d.domestic.realIp || !fakeIp)) rules.push(domestic)
  if (fakeIp) rules.push({ query_type: ['A', 'AAAA'], server: 'fakeip' })
  if (domestic && fakeIp && !d.domestic.realIp) rules.push(domestic)
  return { servers, rules, final: d.preventLeak ? 'remote' : 'domestic', strategy: b.ipv6 ? 'prefer_ipv4' : 'ipv4_only' }
}

function renderSingbox(s: Snapshot, mask: boolean, ctx: RenderCtx): RenderResult {
  const b = s.baseSettings
  const groups = [...s.groups].sort((a, b) => a.order - b.order)
  const subs = s.subscriptions.filter((x) => x.enabled)
  const outbounds: Obj[] = []
  for (const g of groups) {
    const members = [...g.members.map((m) => groupName(s, m)), ...expandGroupNodes(g, ctx).map((n) => n.name)]
    const o: Obj = { type: g.type === 'select' ? 'selector' : 'urltest', tag: g.name, outbounds: members.length ? members : ['DIRECT'] }
    if (g.type !== 'select') Object.assign(o, { url: g.testUrl || 'https://www.gstatic.com/generate_204', interval: sbDuration(g.testInterval ?? 300), tolerance: g.tolerance ?? 50 })
    outbounds.push(o)
  }
  const seen = new Set<string>()
  for (const sub of subs) {
    for (const n of ctx.nodesOf?.(sub.id) ?? []) {
      if (seen.has(n.name)) continue
      seen.add(n.name)
      outbounds.push({ type: SB_PROTO[n.type] ?? n.type, tag: n.name, server: n.server, server_port: 443, '//': '凭据字段已省略' })
    }
  }
  outbounds.push({ type: 'direct', tag: 'DIRECT' })

  const enabled = [...s.rules].sort((a, b) => a.order - b.order).filter((r) => r.enabled)
  const rules: Obj[] = []
  if (b.sniff) rules.push({ action: 'sniff' })
  rules.push({ protocol: 'dns', action: 'hijack-dns' })
  let resolved = false
  let final = 'DIRECT'
  for (const r of enabled) {
    if (r.type === 'MATCH') {
      final = groupName(s, r.target)
      continue
    }
    if (!resolved && IP_RULE_TYPES.includes(r.type) && !r.noResolve && r.type !== 'RULE-SET') {
      rules.push({ action: 'resolve' })
      resolved = true
    }
    const x = sbRule(s, r)
    if (x) rules.push(x)
  }

  const cfg: Obj = {
    log: { level: b.logLevel === 'warning' ? 'warn' : b.logLevel },
    dns: singboxDns(b, groups[0]?.name ?? 'DIRECT'),
    inbounds: [
      { type: 'mixed', tag: 'mixed-in', listen: b.allowLan ? '0.0.0.0' : '127.0.0.1', listen_port: b.mixedPort },
      { type: 'direct', tag: 'dns-in', listen: b.dns.listen.split(':')[0], listen_port: Number(b.dns.listen.split(':')[1] ?? 53) },
      ...(b.tun.enable
        ? [{ type: 'tun', tag: 'tun-in', address: ['172.19.0.1/30'], stack: b.tun.stack, auto_route: b.tun.autoRoute, auto_redirect: b.tun.autoRedirect, exclude_uid: excludeUids(b) }]
        : []),
    ],
    outbounds,
    route: {
      rules,
      rule_set: s.ruleSets
        .filter((r) => r.kind === 'inline' || r.sources.singbox)
        .map((r) => r.kind === 'inline' ? { type: 'inline', tag: r.name, rules: toSingboxRules(r.behavior, r.entries ?? []) } : ({
          type: 'remote',
          tag: r.name,
          format: r.sources.singbox!.format === 'srs' ? 'binary' : 'source',
          url: r.sources.singbox!.url,
          update_interval: sbDuration(r.interval),
          ...(r.viaGroup ? { download_detour: groupName(s, r.viaGroup) } : {}),
        })),
      final,
      auto_detect_interface: true,
    },
    experimental: {
      clash_api: { external_controller: '127.0.0.1:9090', secret: mask ? '******' : 'demo-secret' },
      cache_file: { enabled: true, store_selected: true },
    },
  }
  const merged = deepMerge(cfg, parseSingboxOverride(s.rawOverrides.singbox).obj)
  const text = JSON.stringify(merged, null, 2) + '\n'
  // 找出分组、规则集所在行，供错误定位
  const all = text.split('\n')
  const lines: LineRef[] = []
  for (const g of groups) {
    const i = all.findIndex((l) => l.includes(`"tag": ${JSON.stringify(g.name)}`))
    if (i >= 0) lines.push({ entity: 'group', id: g.id, line: i + 1 })
  }
  void subs
  return { text, lines }
}

export function renderConfig(s: Snapshot, kernel: KernelName, opts: { mask: boolean; ctx?: RenderCtx; client?: ClientProfile }): RenderResult {
  return kernel === 'mihomo' ? renderMihomo(s, opts.mask, opts.client) : renderSingbox(s, opts.mask, opts.ctx ?? {})
}

// ---------------- 校验 ----------------

function validRegex(src: string): boolean {
  try {
    new RegExp(src)
    return true
  } catch {
    return false
  }
}

/** 原始覆盖的检查：解析错误、写了由管理服务生成的部分 */
export function checkOverrides(raw: Snapshot['rawOverrides']): ValidationError[] {
  const errs: ValidationError[] = []
  const m = parseMihomoOverride(raw.mihomo)
  if (m.error) errs.push({ entity: 'raw-mihomo', message: `mihomo 原始覆盖：${m.error}` })
  for (const k of Object.keys(m.obj)) if (MANAGED_KEYS.includes(k)) errs.push({ entity: 'raw-mihomo', message: `mihomo 原始覆盖不能写「${k}」，它由管理服务根据订阅 / 分组 / 规则页面生成` })
  const sb = parseSingboxOverride(raw.singbox)
  if (sb.error) errs.push({ entity: 'raw-singbox', message: `sing-box 原始覆盖：${sb.error}` })
  if ('outbounds' in sb.obj) errs.push({ entity: 'raw-singbox', message: 'sing-box 原始覆盖不能写「outbounds」，它由管理服务根据订阅 / 分组生成' })
  const route = sb.obj.route
  if (isObj(route)) for (const k of ['rules', 'rule_set', 'final']) if (k in route) errs.push({ entity: 'raw-singbox', message: `sing-box 原始覆盖不能写「route.${k}」，它由管理服务根据规则 / 规则集页面生成` })
  return errs
}

/** 保存时的结构检查（第 4 节）：明显错误当场拒绝 */
export function structuralCheck(s: Snapshot): ValidationError[] {
  const errs: ValidationError[] = []
  const groupIds = new Set(s.groups.map((g) => g.id))
  const subIds = new Set(s.subscriptions.map((x) => x.id))
  const ruleSetNames = new Set(s.ruleSets.map((r) => r.name))
  const refOk = (id: string) => (BUILTINS as string[]).includes(id) || groupIds.has(id)

  const names = new Map<string, number>()
  for (const g of s.groups) names.set(g.name, (names.get(g.name) ?? 0) + 1)
  for (const [n, c] of names) if (c > 1) errs.push({ entity: 'group', id: s.groups.find((g) => g.name === n)!.id, message: `分组名称重复：${n}` })
  for (const g of s.groups) {
    if (!g.name.trim()) errs.push({ entity: 'group', id: g.id, message: '分组名称不能为空' })
    for (const m of g.members) if (!refOk(m)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」引用了不存在的分组` })
    for (const p of g.providers) if (!subIds.has(p)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」引用了不存在的订阅` })
    if (g.members.includes(g.id)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」不能引用自己` })
    if (g.filter && !validRegex(g.filter)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」filter 不是合法正则` })
    if (g.excludeFilter && !validRegex(g.excludeFilter)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」exclude-filter 不是合法正则` })
    if (!g.members.length && !g.providers.length) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」没有任何成员或订阅` })
  }
  for (const x of s.subscriptions) {
    if (x.filter && !validRegex(x.filter)) errs.push({ entity: 'subscription', id: x.id, message: `订阅「${x.name}」filter 不是合法正则` })
    if (x.viaGroup && !groupIds.has(x.viaGroup)) errs.push({ entity: 'subscription', id: x.id, message: `订阅「${x.name}」的拉取分组不存在` })
  }
  for (const r of s.ruleSets) {
    if (r.kind === 'inline') {
      const issues = validateInline(r.behavior, r.entries ?? [])
      if (issues.length) errs.push({ entity: 'ruleset', id: r.id, message: `规则集「${r.name}」${issues[0].line ? `第 ${issues[0].line} 行：` : '：'}${issues[0].message}${issues.length > 1 ? `（共 ${issues.length} 处错误）` : ''}` })
      continue
    }
    if (r.sources.mihomo?.format === 'mrs' && r.behavior === 'classical') errs.push({ entity: 'ruleset', id: r.id, message: `规则集「${r.name}」：mrs 格式只支持 domain / ipcidr` })
    if (!r.sources.mihomo && !r.sources.singbox) errs.push({ entity: 'ruleset', id: r.id, message: `规则集「${r.name}」至少要填一个内核的地址` })
    if (r.viaGroup && !groupIds.has(r.viaGroup)) errs.push({ entity: 'ruleset', id: r.id, message: `规则集「${r.name}」的拉取分组不存在` })
  }
  const enabled = [...s.rules].sort((a, b) => a.order - b.order).filter((r) => r.enabled)
  enabled.forEach((r, i) => {
    if (!refOk(r.target)) errs.push({ entity: 'rule', id: r.id, message: `第 ${i + 1} 条规则的目标分组不存在` })
    if (r.type === 'RULE-SET' && !ruleSetNames.has(r.value)) errs.push({ entity: 'rule', id: r.id, message: `第 ${i + 1} 条规则引用的规则集「${r.value}」不存在` })
    if (r.type === 'MATCH' && i !== enabled.length - 1) errs.push({ entity: 'rule', id: r.id, message: 'MATCH 必须是最后一条启用的规则' })
    if (r.type !== 'MATCH' && !r.value.trim()) errs.push({ entity: 'rule', id: r.id, message: `第 ${i + 1} 条规则的值不能为空` })
  })
  if (enabled.length && enabled[enabled.length - 1].type !== 'MATCH') errs.push({ entity: 'rule', message: '最后一条启用的规则必须是 MATCH' })
  errs.push(...checkOverrides(s.rawOverrides))
  errs.push(...checkDns(s))
  return errs
}

const IP_RE = /^(\d{1,3}\.){3}\d{1,3}$|^[0-9a-fA-F:]+$/

export function checkDns(s: Snapshot): ValidationError[] {
  const d = s.baseSettings.dns
  const errs: ValidationError[] = []
  if (!d.nameservers.length) errs.push({ entity: 'base', message: 'DNS：默认 DNS 不能为空' })
  if (!d.bootstrapNameservers.length) errs.push({ entity: 'base', message: 'DNS：基础 DNS 不能为空，否则无法解析节点和 DoH 地址' })
  for (const x of d.bootstrapNameservers) if (!IP_RE.test(x)) errs.push({ entity: 'base', message: `DNS：基础 DNS 必须填 IP，「${x}」不是 IP` })
  for (const name of d.domestic.ruleSets) {
    const rs = s.ruleSets.find((r) => r.name === name)
    if (!rs) errs.push({ entity: 'base', message: `DNS：国内域名判定引用的规则集「${name}」不存在` })
    else if (rs.behavior === 'ipcidr') errs.push({ entity: 'base', message: `DNS：规则集「${name}」是 IP 类，不能用来判定国内域名` })
  }
  if (d.domestic.ruleSets.length && !d.domestic.nameservers.length) errs.push({ entity: 'base', message: 'DNS：已设置国内域名判定，国内 DNS 不能为空' })
  return errs
}

/** 当前内核不支持的能力（切换内核前、应用前检查） */
export function compatIssues(s: Snapshot, kernel: KernelName): ValidationError[] {
  if (kernel === 'mihomo') {
    return s.ruleSets.filter((r) => r.kind === 'remote' && !r.sources.mihomo).map((r) => ({ entity: 'ruleset' as const, id: r.id, message: `规则集「${r.name}」缺少 mihomo 地址` }))
  }
  const caps = CAPABILITIES.singbox
  const errs: ValidationError[] = []
  const LABEL: Record<GroupType, string> = { select: '手动选择', 'url-test': '自动测速', fallback: '故障转移', 'load-balance': '负载均衡' }
  for (const g of s.groups) if (!caps.groupTypes.includes(g.type)) errs.push({ entity: 'group', id: g.id, message: `分组「${g.name}」是${LABEL[g.type]}类型，sing-box 不支持，请改成手动选择或自动测速` })
  for (const r of s.ruleSets) if (r.kind === 'remote' && !r.sources.singbox) errs.push({ entity: 'ruleset', id: r.id, message: `规则集「${r.name}」缺少 sing-box 地址（srs / json）` })
  const names = new Set(s.ruleSets.filter((r) => r.kind === 'inline' || r.sources.singbox).map((r) => r.name))
  for (const r of s.rules.filter((x) => x.enabled)) {
    if (r.type === 'GEOIP' || r.type === 'GEOSITE') {
      const need = `${r.type === 'GEOIP' ? 'geoip' : 'geosite'}-${r.value.toLowerCase()}`
      if (!names.has(need)) errs.push({ entity: 'rule', id: r.id, message: `规则 ${r.type},${r.value} 在 sing-box 下要翻译成规则集「${need}」，请先在规则集页添加` })
    }
  }
  return errs
}

const CIDR4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/

/** 模拟 `mihomo -t` / `sing-box check`：返回带行号的错误 */
export function kernelTest(s: Snapshot, kernel: KernelName, ctx: RenderCtx = {}): ValidationError[] {
  const errs: ValidationError[] = [...compatIssues(s, kernel)]
  const { lines } = renderConfig(s, kernel, { mask: false, ctx })
  const lineOf = (entity: string, id: string) => lines.find((l) => l.entity === entity && l.id === id)?.line
  const enabled = [...s.rules].sort((a, b) => a.order - b.order).filter((r) => r.enabled)
  const tag = kernel === 'mihomo' ? (i: number, raw: string) => `rules[${i}] [${raw}] error` : (i: number) => `route.rules[${i}]`
  enabled.forEach((r, i) => {
    const line = lineOf('rule', r.id)
    const raw = ruleText(s, r)
    if (r.type === 'IP-CIDR') {
      const m = CIDR4.exec(r.value)
      if (!m || m.slice(1, 5).some((x) => +x > 255) || +m[5] > 32) errs.push({ entity: 'rule', id: r.id, line, message: `${tag(i, raw)}: invalid IP prefix: ${r.value}` })
    }
    if (r.type === 'IP-CIDR6' && !/^[0-9a-fA-F:]+\/\d{1,3}$/.test(r.value)) errs.push({ entity: 'rule', id: r.id, line, message: `${tag(i, raw)}: invalid IPv6 prefix: ${r.value}` })
    if (kernel === 'mihomo' && r.type === 'GEOIP' && !/^[A-Za-z]{2}$|^private$/i.test(r.value)) errs.push({ entity: 'rule', id: r.id, line, message: `${tag(i, raw)}: unknown country code: ${r.value}` })
    if (r.type === 'DST-PORT' && !/^\d+(-\d+)?(\/\d+(-\d+)?)*$/.test(r.value)) errs.push({ entity: 'rule', id: r.id, line, message: `${tag(i, raw)}: invalid port: ${r.value}` })
    if (r.type === 'DOMAIN-REGEX' && !validRegex(r.value)) errs.push({ entity: 'rule', id: r.id, line, message: `${tag(i, raw)}: invalid regexp: ${r.value}` })
    if (kernel === 'mihomo' && r.type === 'GEOSITE' && r.value.toLowerCase() === 'nonexist') errs.push({ entity: 'raw-mihomo', line, message: 'geo 数据库缺失，下载失败：可以在 mihomo 原始覆盖中配置 geox-url 换成镜像地址' })
  })
  const byId = new Map(s.groups.map((g) => [g.id, g]))
  const visiting = new Set<string>()
  const done = new Set<string>()
  const dfs = (g: Group, path: string[]): boolean => {
    if (done.has(g.id)) return false
    if (visiting.has(g.id)) {
      errs.push({ entity: 'group', id: g.id, line: lineOf('group', g.id), message: `proxy group [${g.name}]: loop is detected in ProxyGroup, please check following ProxyGroups: [${path.map((id) => byId.get(id)?.name).join(' ')}]` })
      return true
    }
    visiting.add(g.id)
    for (const m of g.members) {
      const c = byId.get(m)
      if (c && dfs(c, [...path, m])) return true
    }
    visiting.delete(g.id)
    done.add(g.id)
    return false
  }
  for (const g of s.groups) if (dfs(g, [g.id])) break
  return errs
}

// ---------------- 哈希与差异 ----------------

function stable(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(stable).join(',')}]`
  if (v && typeof v === 'object') {
    return `{${Object.keys(v as object)
      .sort()
      .filter((k) => (v as Record<string, unknown>)[k] !== undefined && (v as Record<string, unknown>)[k] !== '')
      .map((k) => `${JSON.stringify(k)}:${stable((v as Record<string, unknown>)[k])}`)
      .join(',')}}`
  }
  return JSON.stringify(v)
}

export function hashSnapshot(s: Snapshot): string {
  const canon = stable({ ...s, nodeRegions: s.nodeRegions.map((r) => ({ ...r, probedAt: 0 })) })
  let h1 = 0x811c9dc5
  for (let i = 0; i < canon.length; i++) {
    h1 ^= canon.charCodeAt(i)
    h1 = Math.imul(h1, 0x01000193) >>> 0
  }
  return h1.toString(16).padStart(8, '0')
}

function fieldsChanged<T extends object>(a: T, b: T, labels: Partial<Record<keyof T, string>>): string {
  const out: string[] = []
  for (const k of Object.keys(labels) as (keyof T)[]) {
    if (stable(a[k]) !== stable(b[k])) out.push(labels[k]!)
  }
  return out.join('、')
}

/** 按条目对比两个快照 */
export function diffSnapshots(from: Snapshot, to: Snapshot): DiffItem[] {
  const items: DiffItem[] = []
  const cmp = <T extends { id: string; name: string }>(
    entity: DiffItem['entity'],
    a: T[],
    b: T[],
    labels: Partial<Record<keyof T, string>>,
    label: (x: T) => string,
  ) => {
    const am = new Map(a.map((x) => [x.id, x]))
    const bm = new Map(b.map((x) => [x.id, x]))
    for (const x of b) {
      const old = am.get(x.id)
      if (!old) items.push({ kind: 'added', entity, label: label(x) })
      else {
        const d = fieldsChanged(old, x, labels)
        if (d) items.push({ kind: 'modified', entity, label: label(x), detail: `修改了 ${d}` })
      }
    }
    for (const x of a) if (!bm.has(x.id)) items.push({ kind: 'removed', entity, label: label(x) })
  }
  cmp('subscription', from.subscriptions, to.subscriptions, { name: '名称', url: '地址', interval: '更新间隔', filter: 'filter', enabled: '启用状态', viaGroup: '拉取分组' }, (x) => `订阅「${x.name}」`)
  cmp('group', from.groups, to.groups, { name: '名称', type: '类型', members: '成员', providers: '订阅', filter: 'filter', excludeFilter: 'exclude-filter', testUrl: '测速地址', testInterval: '测速间隔', tolerance: '容差', order: '顺序' }, (x) => `分组「${x.name}」`)
  cmp('ruleset', from.ruleSets, to.ruleSets, { name: '名称', kind: '来源', sources: '地址', entries: '内容', behavior: 'behavior', interval: '更新间隔', viaGroup: '拉取分组' }, (x) => `规则集「${x.name}」${x.kind === 'inline' ? `（手动，${inlineCount(x.entries ?? [])} 条）` : ''}`)

  const ruleLabel = (s: Snapshot, r: Rule) => `规则 ${ruleText(s, r)}`
  const am = new Map(from.rules.map((r) => [r.id, r]))
  const bm = new Map(to.rules.map((r) => [r.id, r]))
  for (const r of to.rules) {
    const old = am.get(r.id)
    if (!old) items.push({ kind: 'added', entity: 'rule', label: ruleLabel(to, r) })
    else {
      const d = fieldsChanged(old, r, { type: '类型', value: '值', target: '目标', noResolve: 'no-resolve', enabled: '启用状态', note: '备注' })
      if (d) items.push({ kind: 'modified', entity: 'rule', label: ruleLabel(to, r), detail: `修改了 ${d}` })
    }
  }
  for (const r of from.rules) if (!bm.has(r.id)) items.push({ kind: 'removed', entity: 'rule', label: ruleLabel(from, r) })
  const orderA = [...from.rules].sort((a, b) => a.order - b.order).map((r) => r.id).filter((id) => bm.has(id))
  const orderB = [...to.rules].sort((a, b) => a.order - b.order).map((r) => r.id).filter((id) => am.has(id))
  if (orderA.join() !== orderB.join()) items.push({ kind: 'moved', entity: 'rule', label: '规则顺序', detail: '调整了规则顺序' })

  if (stable(from.baseSettings) !== stable(to.baseSettings)) items.push({ kind: 'modified', entity: 'base', label: '通用设置', detail: '修改了端口 / DNS / TUN 等设置' })
  if (from.rawOverrides.mihomo !== to.rawOverrides.mihomo) items.push({ kind: 'modified', entity: 'base', label: 'mihomo 原始覆盖', detail: '修改了原始覆盖' })
  if (from.rawOverrides.singbox !== to.rawOverrides.singbox) items.push({ kind: 'modified', entity: 'base', label: 'sing-box 原始覆盖', detail: '修改了原始覆盖' })
  if (stable(from.nodeRegions.map((r) => [r.nodeName, r.country])) !== stable(to.nodeRegions.map((r) => [r.nodeName, r.country])))
    items.push({ kind: 'modified', entity: 'region', label: '节点出口地区映射', detail: '出口地区探测结果变化' })
  return items
}
