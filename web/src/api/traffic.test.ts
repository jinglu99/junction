import { afterEach, describe, expect, it, vi } from 'vitest'
import { getGroupTraffic, trafficRows, type GroupTraffic } from './traffic'

const base: GroupTraffic = {
  supported: true,
  range: 'today',
  since: '2026-12-05',
  total: { upload: 30, download: 300 },
  ungrouped: { upload: 0, download: 0 },
  groups: [],
}

describe('trafficRows', () => {
  it('按流量算条形长度，已删除的分组带标记', () => {
    const rows = trafficRows({
      ...base,
      groups: [
        { key: 'g1', name: '节点选择', upload: 20, download: 180 },
        { key: 'g2', name: '旧分组', upload: 0, download: 50, removed: true },
      ],
    })
    expect(rows.map((r) => [r.name, r.bytes, r.percent, r.removed, r.ungrouped])).toEqual([
      ['节点选择', 200, 100, false, false],
      ['旧分组', 50, 25, true, false],
    ])
  })

  it('未经分组有流量时排在最后，可能比分组还多', () => {
    const rows = trafficRows({ ...base, ungrouped: { upload: 100, download: 300 }, groups: [{ key: 'g1', name: '香港', upload: 0, download: 100 }] })
    expect(rows.map((r) => [r.name, r.percent, r.ungrouped])).toEqual([
      ['香港', 25, false],
      ['未经分组', 100, true],
    ])
  })

  it('没有流量时是空列表', () => {
    expect(trafficRows(base)).toEqual([])
    expect(trafficRows({ ...base, groups: [{ key: 'g1', name: '香港', upload: 0, download: 0 }] })[0].percent).toBe(0)
  })
})

describe('getGroupTraffic', () => {
  afterEach(() => vi.unstubAllGlobals())
  it('按范围请求', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(base), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    vi.stubGlobal('fetch', fetchMock)
    await expect(getGroupTraffic('7d')).resolves.toEqual(base)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/traffic/groups?range=7d')
  })
})
