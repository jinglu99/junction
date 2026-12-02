import { afterEach, describe, expect, it, vi } from 'vitest'
import { mergeConnections, openStream, toLogLine, wsURL, type Connection, type RawConnection, type SocketFactory } from './kernel'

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
