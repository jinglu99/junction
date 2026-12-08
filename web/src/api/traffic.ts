import { request } from './http'

export type TrafficRange = 'today' | '7d' | '30d'

export interface TrafficUsage {
  upload: number
  download: number
}

export interface GroupTrafficItem extends TrafficUsage {
  /** 分组 ID；内核自带的分组（如 GLOBAL）为 name:<名称> */
  key: string
  name: string
  /** 分组已经不在配置里了 */
  removed?: boolean
}

export interface GroupTraffic {
  /** 当前内核能不能统计分组流量；不能时 reason 说明原因 */
  supported: boolean
  reason?: string
  range: TrafficRange
  /** 统计起始日（服务器时区），如 2026-12-05 */
  since: string
  /** 全部连接合计（每条连接只算一次） */
  total: TrafficUsage
  /** 没经过任何分组的连接（规则直接指向 DIRECT / REJECT） */
  ungrouped: TrafficUsage
  /** 经过各分组的流量；一条连接经过几层分组，每层都算一次 */
  groups: GroupTrafficItem[]
}

export const getGroupTraffic = (range: TrafficRange) => request<GroupTraffic>('GET', `/api/traffic/groups?range=${range}`)

export interface TrafficRow extends TrafficUsage {
  key: string
  name: string
  bytes: number
  /** 条形长度：相对流量最多的一行，0–100 */
  percent: number
  removed: boolean
  ungrouped: boolean
}

/** 卡片上的各行：分组按流量从多到少，最后是“未经分组”（有流量时才列出）。 */
export function trafficRows(t: GroupTraffic): TrafficRow[] {
  const rows: TrafficRow[] = t.groups.map((g) => ({
    key: g.key,
    name: g.name,
    upload: g.upload,
    download: g.download,
    bytes: g.upload + g.download,
    percent: 0,
    removed: !!g.removed,
    ungrouped: false,
  }))
  const u = t.ungrouped.upload + t.ungrouped.download
  if (u > 0) rows.push({ key: '_none', name: '未经分组', ...t.ungrouped, bytes: u, percent: 0, removed: false, ungrouped: true })
  const top = Math.max(0, ...rows.map((r) => r.bytes))
  for (const r of rows) r.percent = top ? (r.bytes / top) * 100 : 0
  return rows
}
