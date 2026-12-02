import { afterEach, describe, expect, it, vi } from 'vitest'
import { zashboardUrl, delayClass, fmtAgo, fmtBytes, fmtDuration, fmtInterval, fmtSpeed, fmtTime } from './utils'

describe('fmtBytes', () => {
  it.each([
    [0, '0 B'],
    [512, '512 B'],
    [1024, '1.0 KB'],
    [1536, '1.5 KB'],
    [5 * 1024 ** 2, '5.0 MB'],
    [3 * 1024 ** 3, '3.0 GB'],
    [2 * 1024 ** 5, '2048.0 TB'],
  ])('%d → %s', (n, want) => {
    expect(fmtBytes(n)).toBe(want)
  })

  it('可指定小数位', () => {
    expect(fmtBytes(1536, 2)).toBe('1.50 KB')
  })

  it('fmtSpeed 追加 /s', () => {
    expect(fmtSpeed(2048)).toBe('2.0 KB/s')
  })
})

describe('fmtAgo', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it.each([
    [0, '从未'],
    [-30_000, '30 秒前'],
    [-5 * 60_000, '5 分钟前'],
    [-3 * 3_600_000, '3 小时前'],
    [-2 * 86_400_000, '2 天前'],
    [10_000, '0 秒前'],
  ])('相对现在 %d ms → %s', (offset, want) => {
    vi.useFakeTimers()
    const now = new Date('2026-12-02T12:00:00Z').getTime()
    vi.setSystemTime(now)
    expect(fmtAgo(offset === 0 ? 0 : now + offset)).toBe(want)
  })
})

describe('fmtDuration', () => {
  it.each([
    [5_000, '5s'],
    [65_000, '1m 5s'],
    [3_725_000, '1h 2m'],
    [90_000_000, '1d 1h'],
  ])('%d ms → %s', (ms, want) => {
    expect(fmtDuration(ms)).toBe(want)
  })
})

describe('fmtTime', () => {
  it('按本地时间补零输出', () => {
    expect(fmtTime(new Date(2026, 0, 2, 3, 4, 5).getTime())).toBe('2026-01-02 03:04:05')
  })
})

describe('fmtInterval', () => {
  it.each([
    [86_400 * 2, '2 天'],
    [7_200, '2 小时'],
    [300, '5 分钟'],
    [45, '45 秒'],
  ])('%d 秒 → %s', (sec, want) => {
    expect(fmtInterval(sec)).toBe(want)
  })
})

describe('delayClass', () => {
  it.each([
    [undefined, 'delay-none'],
    [0, 'delay-timeout'],
    [149, 'delay-good'],
    [150, 'delay-mid'],
    [299, 'delay-mid'],
    [300, 'delay-bad'],
  ])('%s → %s', (d, want) => {
    expect(delayClass(d)).toBe(want)
  })
})

describe('zashboardUrl', () => {
  it('预填本站的 /kernel 反代地址', () => {
    const u = zashboardUrl({ hostname: '192.168.1.10', port: '8080', protocol: 'http:' })
    expect(u.startsWith('/ui/#/setup?')).toBe(true)
    const q = new URLSearchParams(u.split('?')[1])
    expect([q.get('hostname'), q.get('port'), q.get('secondaryPath'), q.get('disableUpgradeCore')]).toEqual(['192.168.1.10', '8080', '/kernel', '1'])
  })
  it('没有端口时按协议补默认端口', () => {
    expect(new URLSearchParams(zashboardUrl({ hostname: 'h', port: '', protocol: 'https:' }).split('?')[1]).get('port')).toBe('443')
    expect(new URLSearchParams(zashboardUrl({ hostname: 'h', port: '', protocol: 'http:' }).split('?')[1]).get('port')).toBe('80')
  })
})
