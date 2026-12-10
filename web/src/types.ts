export type GroupType = 'select' | 'url-test' | 'fallback' | 'load-balance'
export type Builtin = 'DIRECT' | 'REJECT'
export const BUILTINS: Builtin[] = ['DIRECT', 'REJECT']

export interface Subscription {
  id: string
  name: string
  url: string
  interval: number
  filter?: string
  enabled: boolean
  viaGroup?: string
  /** 前置代理（链式）：这个订阅的节点先经该分组连出 */
  dialerGroup?: string
  /** 不填是远程订阅；manual 是手动填写的节点 */
  kind?: 'manual'
  /** 手动订阅的节点内容；服务端返回的是打码值 */
  content?: string
}

export interface Group {
  id: string
  name: string
  type: GroupType
  members: string[]
  providers: string[]
  filter?: string
  excludeFilter?: string
  testUrl?: string
  testInterval?: number
  tolerance?: number
  order: number
  auto?: 'region' | 'fallback'
}

export type RuleSetBehavior = 'domain' | 'ipcidr' | 'classical'
export type MihomoRuleSetFormat = 'mrs' | 'yaml' | 'text'
export type SingboxRuleSetFormat = 'srs' | 'json'

export interface RuleSet {
  id: string
  name: string
  behavior: RuleSetBehavior
  /** remote：内核按间隔从 URL 拉取；inline：网页上手动编辑 */
  kind: 'remote' | 'inline'
  /** inline 的条目，每行一条 */
  entries?: string[]
  interval: number
  viaGroup?: string
  sources: {
    mihomo?: { url: string; format: MihomoRuleSetFormat }
    singbox?: { url: string; format: SingboxRuleSetFormat }
  }
}

export type KernelName = 'mihomo' | 'singbox'

export interface Capabilities {
  providers: boolean
  hotReload: boolean
  groupTypes: GroupType[]
  groupFilter: boolean
  runtime: { providers: boolean; geoUpdate: boolean; dnsQuery: boolean }
}

export interface BaseSettings {
  mixedPort: number
  allowLan: boolean
  logLevel: 'debug' | 'info' | 'warning' | 'error' | 'silent'
  ipv6: boolean
  dns: {
    listen: string
    mode: 'fake-ip' | 'redir-host'
    fakeIpRange: string
    fakeIpFilter: string[]
    /** 防 DNS 泄漏：非国内域名经代理查询境外 DoH */
    preventLeak: boolean
    /** 默认 DNS（境外 DoH） */
    nameservers: string[]
    domestic: {
      /** 国内域名判定：引用的规则集名称 */
      ruleSets: string[]
      /** 国内 DNS，直连查询 */
      nameservers: string[]
      /** 国内域名返回真实 IP（仅 fake-ip） */
      realIp: boolean
    }
    /** 基础 DNS：解析节点和 DoH 自身域名，必须是 IP */
    bootstrapNameservers: string[]
  }
  tun: {
    enable: boolean
    stack: 'system' | 'gvisor' | 'mixed'
    autoRoute: boolean
    autoRedirect: boolean
    dnsHijack: string[]
    excludeUid: number[]
  }
  sniff: boolean
}

export interface RawOverrides {
  mihomo: string
  singbox: string
}

export const RULE_TYPES = [
  'DOMAIN',
  'DOMAIN-SUFFIX',
  'DOMAIN-KEYWORD',
  'DOMAIN-REGEX',
  'GEOSITE',
  'IP-CIDR',
  'IP-CIDR6',
  'GEOIP',
  'SRC-IP-CIDR',
  'DST-PORT',
  'PROCESS-NAME',
  'RULE-SET',
  'MATCH',
] as const
export type RuleType = (typeof RULE_TYPES)[number]
export const IP_RULE_TYPES: RuleType[] = ['IP-CIDR', 'IP-CIDR6', 'GEOIP', 'RULE-SET']

export interface Rule {
  id: string
  order: number
  type: RuleType
  value: string
  target: string
  noResolve: boolean
  enabled: boolean
  note: string
}

export interface NodeRegion {
  subscriptionId: string
  nodeName: string
  country: string
  probedAt: number
}

export interface Snapshot {
  subscriptions: Subscription[]
  groups: Group[]
  ruleSets: RuleSet[]
  rules: Rule[]
  baseSettings: BaseSettings
  rawOverrides: RawOverrides
  nodeRegions: NodeRegion[]
  inbounds: Inbound[]
}

export type InboundType = 'shadowsocks'

/** 让外部设备连回来的入站；password 在页面上是打码值 */
export interface Inbound {
  id: string
  name: string
  type: InboundType
  port: number
  enabled: boolean
  /** 空 = 走主规则；DIRECT = 全部直连；否则是分组 ID */
  exit: string
  cipher: string
  password: string
  udp: boolean
}

export interface Revision {
  id: number
  createdAt: number
  message: string
  snapshot: Snapshot
  snapshotHash: string
  renderedYaml: string
}

export interface AppState {
  appliedRevisionId: number
  workingVersion: number
  autoApply: boolean
}

export interface ValidationError {
  entity: 'rule' | 'group' | 'subscription' | 'ruleset' | 'base' | 'raw-mihomo' | 'raw-singbox' | 'inbound'
  id?: string
  message: string
  line?: number
}

export interface DiffItem {
  kind: 'added' | 'removed' | 'modified' | 'moved'
  entity: 'subscription' | 'group' | 'ruleset' | 'rule' | 'base' | 'region' | 'inbound'
  label: string
  detail?: string
}

export interface ProxyNode {
  name: string
  type: string
  server: string
}

export interface ProbeResult {
  ok: boolean
  status?: number
  reason?: string
  nodes: ProxyNode[]
  protocols: Record<string, number>
  filteredCount: number
}

export type ApplyStep = 'render' | 'validate' | 'write-cache' | 'write' | 'reload' | 'record'

export interface ExportLink {
  id: string
  name: string
  token: string
  includeTun: boolean
  allowPublic: boolean
  createdAt: number
  lastFetchedAt: number
  fetchCount: number
  publicFetchCount: number
  lastIp?: string
  lastSource?: 'lan' | 'public'
  /** 经家里哪个入站上网（入站 ID）；空表示照常导出订阅节点 */
  viaInbound: string
  /** 额外规则，排在主规则前面（决策 D59） */
  rules: ExportRule[]
  /** 兜底 MATCH 的目标；空表示沿用主规则 */
  matchTarget: string
  /** 经家里上网时同时带上订阅节点（决策 D60） */
  withNodes: boolean
  /** 独立规则：不带主规则，rules 是全部规则、matchTarget 必填；经家里时总是独立规则（决策 D61） */
  ownRules: boolean
}

/** 导出链接的额外规则：target 是分组 ID、DIRECT、REJECT 或 HOME；RULE-SET 的 value 是规则集 ID */
export interface ExportRule {
  type: Exclude<RuleType, 'MATCH'>
  value: string
  target: string
  noResolve: boolean
  note: string
}

export interface PublicAccess {
  enabled: boolean
  baseUrl: string
  listen: string
  trustedProxies: string[]
}

export interface PublicAccessInfo extends PublicAccess {
  /** 监听地址由环境变量 PUBLIC_LISTEN_ADDR 固定，页面上只读 */
  listenFixed: boolean
  /** 订阅端口当前实际监听的地址，没有监听时为空 */
  listening: string
}

export interface PublicCheckResult {
  ok: boolean
  message: string
}
