import type { BaseSettings, Group, NodeRegion, ProxyNode, RawOverrides, Rule, RuleSet, Snapshot, Subscription } from '../types'

export const DEFAULT_BASE_SETTINGS: BaseSettings = {
  mixedPort: 7890,
  allowLan: true,
  logLevel: 'info',
  ipv6: false,
  dns: {
    listen: '0.0.0.0:53',
    mode: 'fake-ip',
    fakeIpRange: '198.18.0.1/16',
    fakeIpFilter: ['+.lan', '+.local'],
    preventLeak: true,
    nameservers: ['https://1.1.1.1/dns-query', 'https://dns.google/dns-query'],
    domestic: {
      ruleSets: ['geosite-cn', 'private'],
      nameservers: ['https://dns.alidns.com/dns-query', 'https://doh.pub/dns-query'],
      realIp: true,
    },
    bootstrapNameservers: ['223.5.5.5', '119.29.29.29'],
  },
  tun: {
    enable: true,
    stack: 'mixed',
    autoRoute: true,
    autoRedirect: true,
    dnsHijack: ['any:53', 'tcp://any:53'],
    excludeUid: [],
  },
  sniff: true,
}

export const DEFAULT_RAW_OVERRIDES: RawOverrides = {
  mihomo: `# 深度合并到 mihomo 配置上，只写通用设置里没有的项
unified-delay: true
tcp-concurrent: true
geox-url:
  geoip: https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/geoip.dat
`,
  singbox: `{
  "// 说明": "深度合并到 sing-box 配置上，只写通用设置里没有的项",
  "experimental": {
    "cache_file": { "store_fakeip": true }
  }
}
`,
}

const MRS = 'https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo'
const SRS = 'https://github.com/MetaCubeX/meta-rules-dat/raw/sing/geo'

/** 由 MetaCubeX 规则集路径生成两个内核的地址 */
export function metaSources(path: string): RuleSet['sources'] {
  return { mihomo: { url: `${MRS}/${path}.mrs`, format: 'mrs' }, singbox: { url: `${SRS}/${path}.srs`, format: 'srs' } }
}

export interface RuleSetPreset {
  name: string
  path: string
  behavior: RuleSet['behavior']
  desc: string
  entries: number
}

export const RULESET_PRESETS: RuleSetPreset[] = [
  { name: 'geosite-cn', path: 'geosite/cn', behavior: 'domain', desc: '中国大陆常用域名', entries: 112840 },
  { name: 'geoip-cn', path: 'geoip/cn', behavior: 'ipcidr', desc: '中国大陆 IP 段', entries: 8862 },
  { name: 'private', path: 'geosite/private', behavior: 'domain', desc: '局域网与保留域名', entries: 132 },
  { name: 'geoip-private', path: 'geoip/private', behavior: 'ipcidr', desc: '局域网与保留 IP 段', entries: 22 },
  { name: 'geosite-openai', path: 'geosite/openai', behavior: 'domain', desc: 'OpenAI / ChatGPT', entries: 41 },
  { name: 'geosite-anthropic', path: 'geosite/anthropic', behavior: 'domain', desc: 'Anthropic / Claude', entries: 9 },
  { name: 'geosite-google', path: 'geosite/google', behavior: 'domain', desc: 'Google 全家桶', entries: 1023 },
  { name: 'geosite-youtube', path: 'geosite/youtube', behavior: 'domain', desc: 'YouTube', entries: 118 },
  { name: 'geosite-netflix', path: 'geosite/netflix', behavior: 'domain', desc: 'Netflix', entries: 35 },
  { name: 'geosite-telegram', path: 'geosite/telegram', behavior: 'domain', desc: 'Telegram 域名', entries: 27 },
  { name: 'geoip-telegram', path: 'geoip/telegram', behavior: 'ipcidr', desc: 'Telegram IP 段', entries: 14 },
  { name: 'geosite-github', path: 'geosite/github', behavior: 'domain', desc: 'GitHub', entries: 52 },
  { name: 'geosite-apple-cn', path: 'geosite/apple-cn', behavior: 'domain', desc: 'Apple 中国大陆服务', entries: 76 },
  { name: 'geosite-geolocation-!cn', path: 'geosite/geolocation-!cn', behavior: 'domain', desc: '非中国大陆常用域名', entries: 25317 },
]

/** 规则集样本内容，仅用于 demo 中的规则命中模拟 */
export const RULESET_SAMPLE: Record<string, string[]> = {
  'geosite-cn': ['baidu.com', 'qq.com', 'taobao.com', 'tmall.com', 'jd.com', 'bilibili.com', 'zhihu.com', 'weibo.com', 'douyin.com', 'aliyun.com', '163.com', 'sina.com.cn', 'meituan.com', 'cn'],
  private: ['localhost', 'lan', 'local', 'home.arpa'],
  'geosite-openai': ['openai.com', 'chatgpt.com', 'oaistatic.com', 'oaiusercontent.com'],
  'geosite-anthropic': ['anthropic.com', 'claude.ai'],
  'geosite-google': ['google.com', 'googleapis.com', 'gstatic.com', 'youtube.com', 'ggpht.com'],
  'geosite-youtube': ['youtube.com', 'googlevideo.com', 'ytimg.com'],
  'geosite-netflix': ['netflix.com', 'nflxvideo.net', 'nflximg.net'],
  'geosite-telegram': ['telegram.org', 't.me'],
  'geosite-github': ['github.com', 'githubusercontent.com', 'github.io'],
  'geoip-telegram': ['91.108.0.0/16', '149.154.160.0/20'],
  'geoip-cn': ['114.114.0.0/16', '223.5.0.0/16', '180.101.0.0/16'],
}

/** 模拟的远程订阅内容：URL 关键字 → 节点列表 */
const AIR_NODES: ProxyNode[] = [
  { name: '剩余流量：312.4 GB', type: 'ss', server: 'info.example' },
  { name: '套餐到期：2027-03-01', type: 'ss', server: 'info.example' },
  { name: '香港 01', type: 'vmess', server: 'hk1.air-edge.net' },
  { name: '香港 02', type: 'vmess', server: 'hk2.air-edge.net' },
  { name: '香港 03 IPLC', type: 'trojan', server: 'hk3.air-edge.net' },
  { name: '日本 01', type: 'vmess', server: 'jp1.air-edge.net' },
  { name: '日本 02', type: 'trojan', server: 'jp2.air-edge.net' },
  { name: '新加坡 01', type: 'vmess', server: 'sg1.air-edge.net' },
  { name: '台湾 01', type: 'vmess', server: 'tw1.air-edge.net' },
  { name: '美国 01', type: 'hysteria2', server: 'us1.air-edge.net' },
  { name: '美国 02', type: 'hysteria2', server: 'us2.air-edge.net' },
]

const JMS_NODES: ProxyNode[] = [
  { name: 'c71s1', type: 'ss', server: 'c71s1.jamjams.net' },
  { name: 'c71s2', type: 'ss', server: 'c71s2.jamjams.net' },
  { name: 'c71s3', type: 'vmess', server: 'c71s3.jamjams.net' },
  { name: 'c71s4', type: 'vmess', server: 'c71s4.jamjams.net' },
  { name: 'c71s5', type: 'vmess', server: 'c71s5.jamjams.net' },
]

export const NODE_COUNTRY: Record<string, string> = {
  c71s1: 'US',
  c71s2: 'US',
  c71s3: 'JP',
  c71s4: 'US',
  c71s5: 'US',
}

export const COUNTRY_NAME: Record<string, string> = {
  US: '美国',
  JP: '日本',
  HK: '香港',
  SG: '新加坡',
  TW: '台湾',
  KR: '韩国',
  DE: '德国',
  GB: '英国',
}

export function remoteSubscription(url: string): { status: number; contentType: string; nodes: ProxyNode[]; needProxy?: boolean } {
  if (url.includes('404')) return { status: 404, contentType: 'text/html', nodes: [] }
  if (url.includes('html')) return { status: 200, contentType: 'text/html', nodes: [] }
  if (url.includes('empty')) return { status: 200, contentType: 'text/plain', nodes: [] }
  if (url.includes('jmssub')) return { status: 200, contentType: 'text/plain', nodes: JMS_NODES }
  if (url.includes('air-edge') || url.includes('example-air')) return { status: 200, contentType: 'text/yaml', nodes: AIR_NODES }
  const blocked = url.includes('blocked')
  let h = 0
  for (const c of url) h = (h * 31 + c.charCodeAt(0)) >>> 0
  const regions = ['香港', '日本', '新加坡', '美国', '台湾', '韩国']
  const types = ['vmess', 'trojan', 'ss', 'vless', 'hysteria2']
  const n = 6 + (h % 7)
  const nodes: ProxyNode[] = []
  for (let i = 0; i < n; i++) {
    const r = regions[(h + i) % regions.length]
    nodes.push({ name: `${r} ${String(i + 1).padStart(2, '0')}`, type: types[(h >> i) % types.length], server: `n${i + 1}.sub-${h % 1000}.net` })
  }
  return { status: 200, contentType: 'text/yaml', nodes, needProxy: blocked }
}

const sub = (s: Subscription) => s
const grp = (g: Group) => g
const rs = (r: Omit<RuleSet, 'kind'> & { kind?: RuleSet['kind'] }): RuleSet => ({ kind: 'remote', ...r })

const SUB_AIR = sub({
  id: 's_air',
  name: '机场A',
  url: 'https://sub.air-edge.net/api/v1/client/subscribe?token=9b1f0c2e7a4d48a6',
  interval: 3600,
  filter: '香港|日本|新加坡|台湾|美国',
  enabled: true,
})
const SUB_JMS = sub({
  id: 's_jms',
  name: 'JMS',
  url: 'https://jmssub.net/members/getsub.php?service=702314&id=4c1d7e9a-3b55-4f0e-a1c2-77d5e3b0c71s',
  interval: 86400,
  enabled: true,
})

const TEST_URL = 'https://www.gstatic.com/generate_204'

function baseGroups(withJms: boolean): Group[] {
  const groups: Group[] = [
    grp({ id: 'g_select', name: '节点选择', type: 'select', members: ['g_auto', 'g_hk', 'g_jp', 'g_us'], providers: [], order: 0 }),
    grp({ id: 'g_auto', name: '自动选择', type: 'url-test', members: [], providers: ['s_air'], testUrl: TEST_URL, testInterval: 300, tolerance: 50, order: 1 }),
    grp({ id: 'g_hk', name: '香港', type: 'url-test', members: [], providers: ['s_air'], filter: '香港|HK', testUrl: TEST_URL, testInterval: 300, tolerance: 50, order: 2 }),
    grp({ id: 'g_jp', name: '日本', type: 'url-test', members: [], providers: ['s_air'], filter: '日本|JP', testUrl: TEST_URL, testInterval: 300, tolerance: 50, order: 3 }),
    grp({ id: 'g_us', name: '美国', type: 'fallback', members: [], providers: ['s_air'], filter: '美国|US', testUrl: TEST_URL, testInterval: 300, order: 4 }),
    grp({ id: 'g_media', name: '流媒体', type: 'select', members: ['g_hk', 'g_jp', 'g_us', 'g_select'], providers: [], order: 8 }),
    grp({ id: 'g_ai', name: 'AI 服务', type: 'select', members: ['g_us', 'g_jp', 'g_select'], providers: [], order: 9 }),
    grp({ id: 'g_final', name: '漏网之鱼', type: 'select', members: ['g_select', 'DIRECT'], providers: [], order: 10 }),
  ]
  if (withJms) {
    groups.find((g) => g.id === 'g_select')!.members.push('g_jms_us', 'g_jms_jp', 'g_jms_other', 'DIRECT')
    groups.find((g) => g.id === 'g_auto')!.providers.push('s_jms')
    groups.find((g) => g.id === 'g_ai')!.members.splice(1, 0, 'g_jms_us')
    groups.push(
      grp({ id: 'g_jms_us', name: 'JMS-美国', type: 'url-test', members: [], providers: ['s_jms'], filter: '^(c71s1|c71s2|c71s4)$', testUrl: TEST_URL, testInterval: 300, tolerance: 50, order: 5, auto: 'region' }),
      grp({ id: 'g_jms_jp', name: 'JMS-日本', type: 'url-test', members: [], providers: ['s_jms'], filter: '^(c71s3)$', testUrl: TEST_URL, testInterval: 300, tolerance: 50, order: 6, auto: 'region' }),
      grp({ id: 'g_jms_other', name: 'JMS-未分类', type: 'select', members: [], providers: ['s_jms'], excludeFilter: '^(c71s1|c71s2|c71s3|c71s4)$', order: 7, auto: 'fallback' }),
    )
  } else {
    groups.find((g) => g.id === 'g_select')!.members.push('DIRECT')
  }
  return groups
}

function ruleSets(withAi: boolean): RuleSet[] {
  const list: RuleSet[] = [
    rs({ id: 'r_private', name: 'private', behavior: 'domain', interval: 86400, sources: metaSources('geosite/private') }),
    rs({ id: 'r_cn', name: 'geosite-cn', behavior: 'domain', interval: 86400, sources: metaSources('geosite/cn') }),
    rs({ id: 'r_cnip', name: 'geoip-cn', behavior: 'ipcidr', interval: 86400, sources: metaSources('geoip/cn') }),
    rs({ id: 'r_netflix', name: 'geosite-netflix', behavior: 'domain', interval: 86400, viaGroup: 'g_select', sources: metaSources('geosite/netflix') }),
    rs({ id: 'r_tgip', name: 'geoip-telegram', behavior: 'ipcidr', interval: 86400, viaGroup: 'g_select', sources: metaSources('geoip/telegram') }),
  ]
  if (withAi) {
    list.push(rs({ id: 'r_openai', name: 'geosite-openai', behavior: 'domain', interval: 86400, viaGroup: 'g_select', sources: metaSources('geosite/openai') }))
    list.push(
      rs({
        id: 'r_my_direct',
        name: 'my-direct',
        kind: 'inline',
        behavior: 'domain',
        interval: 0,
        sources: {},
        entries: ['# 公司和家里的内网服务，始终直连', '+.corp.example.com', '+.home.arpa', 'nas.example.net', 'git.example.net'],
      }),
      rs({
        id: 'r_my_proxy',
        name: 'my-proxy',
        kind: 'inline',
        behavior: 'classical',
        interval: 0,
        sources: {},
        entries: ['# 需要走代理但规则集里没有的', 'DOMAIN-SUFFIX,huggingface.co', 'DOMAIN-SUFFIX,civitai.com', 'DOMAIN-KEYWORD,pixiv', 'IP-CIDR,149.154.160.0/20,no-resolve'],
      }),
    )
  }
  return list
}

let ruleSeq = 0
function rule(type: Rule['type'], value: string, target: string, note = '', noResolve = false): Rule {
  ruleSeq++
  return { id: `rule_${type}_${value}`.replace(/[^\w-]/g, '_'), order: ruleSeq, type, value, target, noResolve, enabled: true, note }
}

function rules(withAi: boolean, withJms: boolean): Rule[] {
  ruleSeq = 0
  const list: Rule[] = [
    rule('DST-PORT', '853', 'REJECT', '阻止 DoT，防 DNS 泄漏'),
    rule('DOMAIN-SUFFIX', 'local', 'DIRECT', '本地域名'),
    rule('RULE-SET', 'private', 'DIRECT', '局域网'),
    rule('IP-CIDR', '192.168.0.0/16', 'DIRECT', '家里内网', true),
  ]
  if (withAi) {
    list.push(rule('RULE-SET', 'my-direct', 'DIRECT', '手动规则集：内网直连'))
    list.push(rule('RULE-SET', 'my-proxy', 'g_select', '手动规则集：补充代理'))
    list.push(rule('DOMAIN-SUFFIX', 'anthropic.com', 'g_ai', 'Claude'))
    list.push(rule('RULE-SET', 'geosite-openai', 'g_ai', 'ChatGPT'))
  }
  list.push(
    rule('RULE-SET', 'geosite-netflix', 'g_media', '奈飞'),
    rule('DOMAIN-KEYWORD', 'youtube', 'g_media'),
    rule('DOMAIN-SUFFIX', 'github.com', 'g_select'),
    rule('RULE-SET', 'geoip-telegram', 'g_select', 'Telegram', true),
  )
  if (withJms) list.push(rule('DOMAIN-SUFFIX', 'nyaa.si', 'g_jms_us', '走 JMS 美国'))
  list.push(
    rule('DOMAIN-SUFFIX', 'bilibili.com', 'DIRECT'),
    rule('RULE-SET', 'geosite-cn', 'DIRECT', '国内域名'),
    rule('GEOIP', 'CN', 'DIRECT', '国内 IP'),
    rule('MATCH', '', 'g_final'),
  )
  return list
}

function regions(): NodeRegion[] {
  const t = Date.now() - 3 * 86400_000
  return ['c71s1', 'c71s2', 'c71s3', 'c71s4'].map((n) => ({ subscriptionId: 's_jms', nodeName: n, country: NODE_COUNTRY[n], probedAt: t }))
}

/** 生成种子历史：#1 初始化 → #2 添加机场A → #3 添加 JMS 与地区分组 → #4 加 AI 规则 */
export function seedSnapshots(): { message: string; snapshot: Snapshot; ago: number }[] {
  const s1: Snapshot = {
    subscriptions: [],
    groups: [],
    ruleSets: [],
    rules: [{ id: 'rule_init', order: 1, type: 'MATCH', value: '', target: 'DIRECT', noResolve: false, enabled: true, note: '' }],
    baseSettings: DEFAULT_BASE_SETTINGS,
    rawOverrides: DEFAULT_RAW_OVERRIDES,
    nodeRegions: [],
    inbounds: [],
  }
  const s2: Snapshot = { subscriptions: [SUB_AIR], groups: baseGroups(false), ruleSets: ruleSets(false), rules: rules(false, false), baseSettings: DEFAULT_BASE_SETTINGS,
    rawOverrides: DEFAULT_RAW_OVERRIDES, nodeRegions: [], inbounds: [] }
  const s3: Snapshot = { subscriptions: [SUB_AIR, SUB_JMS], groups: baseGroups(true), ruleSets: ruleSets(false), rules: rules(false, true), baseSettings: DEFAULT_BASE_SETTINGS,
    rawOverrides: DEFAULT_RAW_OVERRIDES, nodeRegions: regions(), inbounds: [] }
  const s4: Snapshot = { subscriptions: [SUB_AIR, SUB_JMS], groups: baseGroups(true), ruleSets: ruleSets(true), rules: rules(true, true), baseSettings: DEFAULT_BASE_SETTINGS,
    rawOverrides: DEFAULT_RAW_OVERRIDES, nodeRegions: regions(), inbounds: [] }
  return [
    { message: '初始化', snapshot: s1, ago: 9 * 86400_000 },
    { message: '添加订阅「机场A」及基础分流', snapshot: s2, ago: 8 * 86400_000 },
    { message: '添加订阅「JMS」，按出口地区分组', snapshot: s3, ago: 3 * 86400_000 },
    { message: '新增 AI 服务分流', snapshot: s4, ago: 5 * 3600_000 },
  ]
}

export const KERNEL_VERSION = { mihomo: 'v1.19.17', singbox: 'v1.12.12' }
