import type { Group, Inbound, Snapshot } from './types'

export const SS_CIPHERS = [
  { value: '2022-blake3-aes-128-gcm', label: '2022-blake3-aes-128-gcm（推荐）' },
  { value: '2022-blake3-aes-256-gcm', label: '2022-blake3-aes-256-gcm' },
  { value: '2022-blake3-chacha20-poly1305', label: '2022-blake3-chacha20-poly1305（没有 AES 硬件加速的设备更快）' },
]

/** 已被占用的端口及占用者：代理端口、DNS 监听端口、其他启用的入站 */
export function usedPorts(s: Snapshot, except = ''): Map<number, string> {
  const m = new Map<number, string>([[s.baseSettings.mixedPort, '代理端口']])
  const dns = Number(s.baseSettings.dns.listen.split(':').pop())
  if (dns) m.set(dns, 'DNS 监听端口')
  for (const x of s.inbounds) if (x.enabled && x.id !== except) m.set(x.port, `入站「${x.name}」`)
  return m
}

/** 新建入站时建议的端口：从 8388 开始第一个没被占用的 */
export function suggestPort(s: Snapshot): number {
  const used = usedPorts(s)
  let p = 8388
  while (used.has(p)) p++
  return p
}

/** 出口的显示文字 */
export function exitLabel(exit: string, groups: Group[]): string {
  if (!exit) return '走主规则'
  if (exit === 'DIRECT') return '全部直连'
  const g = groups.find((x) => x.id === exit)
  return g ? `固定走「${g.name}」` : '出口分组已删除'
}

export const blankInbound = (s: Snapshot): Inbound => ({
  id: '',
  name: '',
  type: 'shadowsocks',
  port: suggestPort(s),
  enabled: true,
  exit: '',
  cipher: SS_CIPHERS[0].value,
  password: '',
  udp: true,
})
