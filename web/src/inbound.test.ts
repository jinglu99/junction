import { describe, expect, it } from 'vitest'
import { blankInbound, exitLabel, suggestPort, usedPorts } from './inbound'
import type { Inbound, Snapshot } from './types'

const inb = (id: string, port: number, enabled = true): Inbound => ({ id, name: id, type: 'shadowsocks', port, enabled, exit: '', cipher: 'x', password: '', udp: true })

const snap = (inbounds: Inbound[], mixedPort = 7890, dns = '0.0.0.0:53'): Snapshot =>
  ({ baseSettings: { mixedPort, dns: { listen: dns } }, inbounds, groups: [{ id: 'g1', name: '香港' }] }) as unknown as Snapshot

describe('入站端口', () => {
  it('列出代理端口、DNS 和启用的入站，可以排除自己', () => {
    const s = snap([inb('a', 8388), inb('b', 8389, false)])
    expect([...usedPorts(s)]).toEqual([
      [7890, '代理端口'],
      [53, 'DNS 监听端口'],
      [8388, '入站「a」'],
    ])
    expect(usedPorts(s, 'a').has(8388)).toBe(false)
  })

  it('建议从 8388 起第一个空闲端口', () => {
    expect(suggestPort(snap([]))).toBe(8388)
    expect(suggestPort(snap([inb('a', 8388), inb('b', 8389)], 8390))).toBe(8391)
    expect(suggestPort(snap([inb('a', 8388, false)]))).toBe(8388)
    expect(suggestPort(snap([], 7890, 'bad'))).toBe(8388)
  })

  it('新建时的默认值', () => {
    const x = blankInbound(snap([inb('a', 8388)]))
    expect(x).toMatchObject({ id: '', type: 'shadowsocks', port: 8389, enabled: true, exit: '', cipher: '2022-blake3-aes-128-gcm', udp: true })
  })
})

describe('exitLabel', () => {
  const groups = snap([]).groups
  it.each([
    ['', '走主规则'],
    ['DIRECT', '全部直连'],
    ['g1', '固定走「香港」'],
    ['gone', '出口分组已删除'],
  ])('%s → %s', (exit, want) => expect(exitLabel(exit, groups)).toBe(want))
})
