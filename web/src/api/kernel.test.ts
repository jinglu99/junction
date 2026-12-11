import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Snapshot } from '../types'
import {
  DEFAULT_TEST_URL,
  dnsQuery,
  dnsStatusText,
  inIPv4Range,
  lastDelay,
  mergeConnections,
  mergeProviderNodes,
  openStream,
  optionDelay,
  providerNodes,
  proxyGroups,
  restartKernel,
  rrTypeName,
  runtimeRules,
  selectionChain,
  startLive,
  stopLive,
  testProxyDelay,
  toLogLine,
  waitKernel,
  wsURL,
  type Connection,
  type KernelProvider,
  type KernelProxy,
  type RawConnection,
  type SocketFactory,
} from './kernel'

const raw = (id: string, up: number, down: number, extra: Partial<RawConnection['metadata']> = {}): RawConnection => ({
  id,
  metadata: { network: 'tcp', sourceIP: '192.168.1.5', destinationIP: '1.2.3.4', destinationPort: '443', host: 'example.com', ...extra },
  upload: up,
  download: down,
  start: '2026-12-03T00:00:00Z',
  chains: ['DIRECT', '默认'],
  rule: 'Match',
  rulePayload: '',
})

describe('mergeConnections', () => {
  it('首次出现的连接速率为 0，字段按内核格式转换', () => {
    const { active, closed } = mergeConnections([], { downloadTotal: 0, uploadTotal: 0, connections: [raw('a', 10, 20)] }, 0, 1000)
    expect(closed).toEqual([])
    expect(active[0]).toMatchObject({ id: 'a', host: 'example.com', port: 443, sourceIP: '192.168.1.5', chains: ['DIRECT', '默认'], upSpeed: 0, downSpeed: 0, start: Date.parse('2026-12-03T00:00:00Z') })
  })

  it('按间隔算速率；消失的连接移到已关闭并清零速率', () => {
    const first = mergeConnections([], { downloadTotal: 0, uploadTotal: 0, connections: [raw('a', 0, 0), raw('b', 0, 0)] }, 0, 1000).active
    const { active, closed } = mergeConnections(first, { downloadTotal: 0, uploadTotal: 0, connections: [raw('a', 1000, 4000)] }, 2000, 3000)
    expect(active[0]).toMatchObject({ upSpeed: 500, downSpeed: 2000 })
    expect(closed).toHaveLength(1)
    expect(closed[0]).toMatchObject({ id: 'b', closedAt: 3000, upSpeed: 0, downSpeed: 0 })
  })

  it('没有域名时用嗅探域名或目标 IP；connections 为 null 时全部关闭', () => {
    const a = mergeConnections([], { downloadTotal: 0, uploadTotal: 0, connections: [raw('a', 0, 0, { host: '', sniffHost: 'sniff.com' }), raw('b', 0, 0, { host: '' })] }, 0, 1).active
    expect(a.map((c) => c.host)).toEqual(['sniff.com', '1.2.3.4'])
    const { active, closed } = mergeConnections(a as Connection[], { downloadTotal: 0, uploadTotal: 0, connections: null }, 1000, 2)
    expect(active).toEqual([])
    expect(closed).toHaveLength(2)
  })
})

describe('toLogLine / wsURL', () => {
  it('日志级别归一，未知级别按 info', () => {
    expect(toLogLine({ type: 'warning', payload: 'x' }, 1, 5)).toEqual({ id: 1, time: 5, level: 'warning', text: 'x' })
    expect(toLogLine({ type: 'warn', payload: 'x' }, 2, 5).level).toBe('warning')
    expect(toLogLine({ type: 'silent' }, 3, 5)).toMatchObject({ level: 'info', text: '' })
  })
  it('按页面协议选 ws / wss，挂在 /kernel 下', () => {
    expect(wsURL('/traffic', { protocol: 'http:', host: 'a:1' })).toBe('ws://a:1/kernel/traffic')
    expect(wsURL('/logs?level=info', { protocol: 'https:', host: 'a' })).toBe('wss://a/kernel/logs?level=info')
  })
})

describe('openStream', () => {
  afterEach(() => vi.useRealTimers())

  it('断线后按 1s、2s 退避重连，连上后退避清零；关闭后不再重连', () => {
    vi.useFakeTimers()
    const sockets: ReturnType<SocketFactory>[] = []
    const factory: SocketFactory = () => {
      const s = { close: vi.fn(), onopen: null, onmessage: null, onclose: null } as unknown as ReturnType<SocketFactory>
      sockets.push(s)
      return s
    }
    const got: string[] = []
    const states: boolean[] = []
    const stop = openStream('ws://x', (d) => got.push(d), (o) => states.push(o), factory)
    const fire = (s: ReturnType<SocketFactory>, ev: 'onopen' | 'onclose') => (s[ev] as unknown as () => void)()
    fire(sockets[0], 'onopen')
    ;(sockets[0].onmessage as unknown as (e: { data: string }) => void)({ data: 'hi' })
    expect(got).toEqual(['hi'])

    fire(sockets[0], 'onclose')
    vi.advanceTimersByTime(999)
    expect(sockets).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(sockets).toHaveLength(2)
    fire(sockets[1], 'onclose')
    vi.advanceTimersByTime(1999)
    expect(sockets).toHaveLength(2)
    vi.advanceTimersByTime(1)
    expect(sockets).toHaveLength(3)
    fire(sockets[2], 'onopen')
    fire(sockets[2], 'onclose')
    vi.advanceTimersByTime(1000)
    expect(sockets).toHaveLength(4)

    stop()
    expect(sockets[3].close).toHaveBeenCalled()
    fire(sockets[3], 'onclose')
    vi.advanceTimersByTime(20_000)
    expect(sockets).toHaveLength(4)
    expect(states).toEqual([true, false, false, true, false, false])
  })
})

describe('startLive', () => {
  let hidden = false
  let listener: (() => void) | undefined
  let urls: string[] = []
  let sockets: ReturnType<SocketFactory>[] = []
  const factory: SocketFactory = (url) => {
    const s = { close: vi.fn(), onopen: null, onmessage: null, onclose: null } as unknown as ReturnType<SocketFactory>
    urls.push(url)
    sockets.push(s)
    return s
  }
  const open = () => sockets.filter((s) => !vi.mocked(s.close).mock.calls.length)
  const setHidden = (h: boolean) => {
    hidden = h
    listener?.()
  }

  beforeEach(() => {
    hidden = false
    listener = undefined
    urls = []
    sockets = []
    vi.stubGlobal('location', { protocol: 'http:', host: 'h' })
    vi.stubGlobal('document', {
      get hidden() {
        return hidden
      },
      addEventListener: (_: string, fn: () => void) => (listener = fn),
      removeEventListener: () => (listener = undefined),
    })
  })
  afterEach(() => {
    stopLive()
    vi.unstubAllGlobals()
  })

  it('切到后台时断开流量、内存、连接，日志保留；切回来立即重连', () => {
    startLive(factory)
    expect(urls).toEqual(['ws://h/kernel/traffic', 'ws://h/kernel/memory', 'ws://h/kernel/connections?interval=1000', 'ws://h/kernel/logs?level=info'])

    setHidden(true)
    expect(open().length).toBe(1)
    expect(open()[0]).toBe(sockets[3])

    setHidden(false)
    expect(urls.slice(4)).toEqual(['ws://h/kernel/traffic', 'ws://h/kernel/memory', 'ws://h/kernel/connections?interval=1000'])
    expect(open().length).toBe(4)
  })

  it('启动时页面就在后台则先不连，可见后再连；停止后不再响应可见性变化', () => {
    hidden = true
    startLive(factory)
    expect(urls.map((u) => u.split('?')[0])).toEqual(['ws://h/kernel/logs'])
    setHidden(false)
    expect(urls).toHaveLength(4)

    stopLive()
    expect(open()).toEqual([])
    expect(listener).toBeUndefined()
  })
})

// ---------- 代理 ----------

const at = '2026-12-03T00:00:00Z'
const node = (name: string, history: KernelProxy['history'] = [], provider = '机场'): KernelProxy => ({ name, type: 'Socks5', 'provider-name': provider, history })
const group = (name: string, type: string, all: string[], extra: Partial<KernelProxy> = {}): KernelProxy => ({ name, type, all, now: all[0], ...extra })
const DIRECT: KernelProxy = { name: 'DIRECT', type: 'Direct' }
const nodeA: KernelProxy = {
  name: '测试节点 A',
  type: 'Socks5',
  'provider-name': '机场',
  history: [{ time: at, delay: 5 }],
  extra: { 'http://t/204': { alive: false, history: [{ time: at, delay: 0 }] } },
}
const only: Record<string, KernelProxy> = {
  GLOBAL: group('GLOBAL', 'Selector', ['DIRECT', '代理']),
  DIRECT,
  REJECT: { name: 'REJECT', type: 'Reject' },
  自动: group('自动', 'URLTest', ['测试节点 A'], { testUrl: 'http://t/204', fixed: '测试节点 A' }),
  代理: group('代理', 'Selector', ['DIRECT', '自动', '测试节点 A'], { now: '自动' }),
}
const providers: Record<string, KernelProvider> = {
  default: { name: 'default', type: 'Proxy', vehicleType: 'Compatible', proxies: [DIRECT, node('只在默认订阅里')] },
  机场: { name: '机场', type: 'Proxy', vehicleType: 'HTTP', proxies: [nodeA] },
}
const proxies = mergeProviderNodes(only, providers)

const snap = (groups: { name: string; order: number; auto?: 'region' | 'fallback'; testUrl?: string }[]): Snapshot => ({
  subscriptions: [],
  ruleSets: [],
  rules: [],
  baseSettings: {
    mixedPort: 7890,
    allowLan: false,
    logLevel: 'info',
    ipv6: false,
    dns: { listen: '', mode: 'redir-host', fakeIpRange: '', fakeIpFilter: [], preventLeak: false, nameservers: [], domestic: { ruleSets: [], nameservers: [], realIp: false }, bootstrapNameservers: [] },
    tun: { enable: false, stack: 'system', autoRoute: false, autoRedirect: false, dnsHijack: [], excludeUid: [] },
    sniff: false,
  },
  rawOverrides: { mihomo: '', singbox: '' },
  nodeRegions: [],
  inbounds: [],
  groups: groups.map((g) => ({ id: g.name, name: g.name, type: 'select', members: [], providers: [], order: g.order, auto: g.auto, testUrl: g.testUrl })),
})

describe('mergeProviderNodes / lastDelay', () => {
  it('订阅里的节点并入代理表；内核自带的默认订阅（内置项和分组）不并入', () => {
    expect(Object.keys(proxies)).toEqual([...Object.keys(only), '测试节点 A'])
    expect(mergeProviderNodes({}, {})).toEqual({})
    expect(mergeProviderNodes(only, { 空: { name: '空', type: 'Proxy', vehicleType: 'HTTP', proxies: [] } })).toEqual(only)
  })

  it('给了测速地址时优先看该地址下的记录，没有再看不区分地址的；0 是超时', () => {
    expect(lastDelay(nodeA)).toBe(5)
    expect(lastDelay(nodeA, 'http://t/204')).toBe(0)
    expect(lastDelay(nodeA, 'http://other')).toBe(5)
    expect(lastDelay(node('没测过'))).toBeUndefined()
    expect(lastDelay(node('没测过', [], ''), 'http://t')).toBeUndefined()
    expect(lastDelay(DIRECT)).toBeUndefined()
    expect(lastDelay(undefined)).toBeUndefined()
  })
})

describe('proxyGroups / optionDelay', () => {
  it('按已应用配置里的顺序排列并跳过 GLOBAL；选项区分分组、内置和节点，节点带所属订阅', () => {
    const gs = proxyGroups(proxies, snap([{ name: '代理', order: 2, testUrl: 'http://t/204' }, { name: '自动', order: 1, auto: 'region' }]))
    expect(gs.map((g) => g.name)).toEqual(['自动', '代理'])
    expect(gs[0]).toMatchObject({ type: 'url-test', fixed: '测试节点 A', testUrl: 'http://t/204', auto: 'region' })
    expect(gs[1]).toMatchObject({ type: 'select', now: '自动', testUrl: 'http://t/204' })
    expect(gs[1].options).toEqual([
      { name: 'DIRECT', kind: 'builtin', type: 'Direct', provider: undefined, proxy: DIRECT },
      { name: '自动', kind: 'group', type: 'URLTest', provider: undefined, proxy: only['自动'] },
      { name: '测试节点 A', kind: 'node', type: 'Socks5', provider: '机场', proxy: nodeA },
    ])
    expect(gs[0].options[0]).toMatchObject({ kind: 'node', provider: '机场' })
  })

  it('没有已应用配置时按内核顺序；配置里没有的分组排在后面；hidden 的不显示', () => {
    const p = { ...only, 隐藏: group('隐藏', 'Selector', ['DIRECT'], { hidden: true }) }
    expect(proxyGroups(p).map((g) => g.name)).toEqual(['自动', '代理'])
    expect(proxyGroups(p, snap([{ name: '自动', order: 1 }])).map((g) => g.name)).toEqual(['自动', '代理'])
  })

  it('测速地址：内核给的优先，其次是配置里的，最后是默认值', () => {
    expect(proxyGroups(proxies, snap([{ name: '代理', order: 1, testUrl: 'http://cfg/204' }]))[0].testUrl).toBe('http://cfg/204')
    expect(proxyGroups({ a: group('a', 'Selector', ['DIRECT'], { testUrl: 'http://k/204' }) })[0].testUrl).toBe('http://k/204')
    expect(proxyGroups(proxies).find((g) => g.name === '代理')?.testUrl).toBe(DEFAULT_TEST_URL)
  })

  it('选项的延迟按分组的测速地址取；分组和内置项不测速', () => {
    const [g] = proxyGroups(proxies, snap([{ name: '代理', order: 1, testUrl: 'http://t/204' }]))
    expect(g.options.map((o) => optionDelay(g, o))).toEqual([undefined, undefined, 0])
    const [other] = proxyGroups(proxies, snap([{ name: '代理', order: 1, testUrl: 'http://other' }]))
    expect(optionDelay(other, other.options[2])).toBe(5)
  })

  it('selectionChain 把分组的选择逐层展开到实际出口，互相引用时不会死循环', () => {
    expect(selectionChain(proxies, '代理')).toEqual(['自动', '测试节点 A'])
    expect(selectionChain(proxies, '自动')).toEqual(['测试节点 A'])
    expect(selectionChain(proxies, 'DIRECT')).toEqual([])
    const loop = { a: group('a', 'Selector', ['b'], { now: 'b' }), b: group('b', 'Selector', ['a'], { now: 'a' }) }
    expect(selectionChain(loop, 'a')).toHaveLength(10)
  })

  it('providerNodes 按订阅名取节点', () => {
    expect(providerNodes(proxies, '机场').map((n) => n.name)).toEqual(['测试节点 A'])
    expect(providerNodes(proxies, '没有')).toEqual([])
  })
})

describe('runtimeRules', () => {
  const kr = [
    { index: 0, type: 'IPCIDR', payload: '10.255.0.0/16', proxy: 'DIRECT', extra: { hitCount: 3, hitAt: '2026-12-03T00:00:00Z' } },
    { index: 1, type: 'Match', payload: '', proxy: '代理', extra: { hitCount: 9 } },
  ]
  const applied: Snapshot = {
    ...snap([]),
    rules: [
      { id: 'a', order: 1, type: 'IP-CIDR', value: '10.255.0.0/16', target: 'DIRECT', noResolve: true, enabled: true, note: '' },
      { id: 'x', order: 2, type: 'DOMAIN', value: 'off.com', target: 'DIRECT', noResolve: false, enabled: false, note: '' },
      { id: 'b', order: 3, type: 'MATCH', value: '', target: 'g-proxy', noResolve: false, enabled: true, note: '' },
    ],
  }

  it('类型和内容用页面上的写法（只算启用的规则），目标和命中次数来自内核', () => {
    expect(runtimeRules(kr, applied)).toEqual([
      { index: 0, type: 'IP-CIDR', payload: '10.255.0.0/16', target: 'DIRECT', hits: 3, hitAt: '2026-12-03T00:00:00Z', disabled: false },
      { index: 1, type: 'MATCH', payload: '', target: '代理', hits: 9, hitAt: undefined, disabled: false },
    ])
  })

  it('对不上或没有已应用配置时，直接显示内核给的类型和内容', () => {
    expect(runtimeRules(kr.slice(1), applied)[0]).toMatchObject({ type: 'Match', payload: '', target: '代理', hits: 9 })
    expect(runtimeRules(kr)[0]).toMatchObject({ type: 'IPCIDR', payload: '10.255.0.0/16', hits: 3 })
    expect(runtimeRules([{ index: 0, type: 'Domain', payload: 'a.com', proxy: 'DIRECT', extra: { disabled: true } }])[0]).toMatchObject({ hits: 0, disabled: true })
  })
})

describe('testProxyDelay', () => {
  let fetchMock: ReturnType<typeof vi.fn>
  beforeEach(() => {
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })
    vi.stubGlobal('location', { hash: '#/proxies' })
    fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
  })
  const reply = (status: number, body: unknown) => fetchMock.mockResolvedValue(new Response(JSON.stringify(body), { status }))

  it('返回内核给的延迟；订阅名、节点名和地址都按转义后的形式传给内核', async () => {
    reply(200, { delay: 42 })
    expect(await testProxyDelay('我的 机场', '香港 01', 'http://t/204', 3000)).toBe(42)
    expect(fetchMock.mock.calls[0][0]).toBe(
      '/kernel/providers/proxies/%E6%88%91%E7%9A%84%20%E6%9C%BA%E5%9C%BA/%E9%A6%99%E6%B8%AF%2001/healthcheck?timeout=3000&url=http%3A%2F%2Ft%2F204',
    )
  })

  it('测不通（504 超时、503 失败）按 0 处理；其他错误原样抛出', async () => {
    reply(504, { message: 'Timeout' })
    expect(await testProxyDelay('机场', 'a', 'http://t')).toBe(0)
    reply(503, { message: 'An error occurred in the delay test' })
    expect(await testProxyDelay('机场', 'a', 'http://t')).toBe(0)
    reply(502, { code: 'kernel_unreachable', message: '无法连接内核 API' })
    await expect(testProxyDelay('机场', 'a', 'http://t')).rejects.toThrow('无法连接内核 API')
  })
})

// ---------- 设置 ----------

describe('waitKernel', () => {
  afterEach(() => vi.useRealTimers())

  it('先等一会儿再开始试；内核恢复后立即返回 true', async () => {
    vi.useFakeTimers()
    let up = false
    const probe = vi.fn(async () => {
      if (!up) throw new Error('down')
    })
    const p = waitKernel(probe, { firstMs: 1500, gapMs: 1000, tries: 3 })
    await vi.advanceTimersByTimeAsync(1499)
    expect(probe).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(probe).toHaveBeenCalledTimes(1)
    up = true
    await vi.advanceTimersByTimeAsync(1000)
    await expect(p).resolves.toBe(true)
    expect(probe).toHaveBeenCalledTimes(2)
  })

  it('一直不恢复时试满次数后返回 false', async () => {
    vi.useFakeTimers()
    const probe = vi.fn(async () => {
      throw new Error('down')
    })
    const p = waitKernel(probe, { firstMs: 100, gapMs: 500, tries: 3 })
    await vi.advanceTimersByTimeAsync(100 + 1500)
    await expect(p).resolves.toBe(false)
    expect(probe).toHaveBeenCalledTimes(3)
  })
})

describe('设置页的接口', () => {
  let fetchMock: ReturnType<typeof vi.fn>
  beforeEach(() => {
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })
    vi.stubGlobal('location', { hash: '#/settings' })
    fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
  })
  const reply = (status: number, body: unknown) => fetchMock.mockResolvedValue(new Response(JSON.stringify(body), { status }))

  it('DNS 查询把域名和类型转义后交给内核；重启返回内核的状态', async () => {
    reply(200, { Status: 0, Answer: [{ name: 'a.com.', type: 1, TTL: 60, data: '1.2.3.4' }] })
    expect(await dnsQuery('a b.com', 'AAAA')).toEqual({ Status: 0, Answer: [{ name: 'a.com.', type: 1, TTL: 60, data: '1.2.3.4' }] })
    expect(fetchMock.mock.calls[0][0]).toBe('/kernel/dns/query?name=a%20b.com&type=AAAA')
    reply(200, { status: 'ok' })
    expect(await restartKernel()).toEqual({ status: 'ok' })
    expect(fetchMock.mock.calls[1][1]).toMatchObject({ method: 'POST' })
  })

  it('记录类型和状态码翻译成中文', () => {
    expect([1, 5, 28, 65, 99].map(rrTypeName)).toEqual(['A', 'CNAME', 'AAAA', 'HTTPS', 'TYPE99'])
    expect(dnsStatusText(0)).toBe('')
    expect(dnsStatusText(3)).toBe('域名不存在')
    expect(dnsStatusText(9)).toBe('查询失败（状态码 9）')
  })

  it('判断 IP 是否在 fake-ip 网段里', () => {
    expect(inIPv4Range('198.18.5.6', '198.18.0.1/16')).toBe(true)
    expect(inIPv4Range('198.19.0.1', '198.18.0.1/16')).toBe(false)
    expect(inIPv4Range('10.1.2.3', '10.0.0.0/8')).toBe(true)
    expect(inIPv4Range('198.18.0.5', '198.18.0.5/32')).toBe(true)
    expect(inIPv4Range('198.18.0.6', '198.18.0.5/32')).toBe(false)
    expect(inIPv4Range('0.0.0.0', '0.0.0.0/0')).toBe(true)
    expect(inIPv4Range('x', '198.18.0.0/16')).toBe(false)
    expect(inIPv4Range('1.2.3.4', '198.18.0.0')).toBe(false)
    expect(inIPv4Range('1.2.3.4', '198.18.0.0/33')).toBe(false)
    expect(inIPv4Range('1.2.3.4', '198.18.0.0/16/8')).toBe(false)
  })
})
