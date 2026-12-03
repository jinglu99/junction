import { beforeEach, describe, expect, it, vi } from 'vitest'

const getState = vi.fn()
const getWorking = vi.fn()
const getKernel = vi.fn()
vi.mock('element-plus', () => ({ ElMessage: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn() }) }))
vi.mock('../api/server', async (orig) => ({ ...(await orig<typeof import('../api/server')>()), getState, getWorking, getKernel }))

// store 加载时会读主题设置、给页面根元素设深色样式；单测环境里没有浏览器，给最小的替身
vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => undefined, removeItem: () => undefined })
vi.stubGlobal('document', { documentElement: { classList: { toggle: () => undefined } }, createElement: () => ({}) })
const { refreshState, store } = await import('./config')

const state = (workingVersion: number, pendingCount: number) => ({
  workingVersion,
  appliedRevisionId: 3,
  autoApply: false,
  kernel: 'mihomo',
  pending: Array.from({ length: pendingCount }, (_, i) => ({ kind: 'group', id: `g${i}`, name: `g${i}`, change: 'modified' })),
})

describe('refreshState', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    store.loaded = true
    store.version = 5
    store.pending = []
    store.appliedRevisionId = 2
  })

  it('草稿版本号没变：只更新状态栏，不重新读草稿', async () => {
    getState.mockResolvedValue(state(5, 2))
    await refreshState()
    expect(store.pending).toHaveLength(2)
    expect(store.appliedRevisionId).toBe(3)
    expect(getWorking).not.toHaveBeenCalled()
  })

  it('草稿版本号变了（后台改了草稿）：整份重新读草稿', async () => {
    getState.mockResolvedValue(state(6, 1))
    getWorking.mockResolvedValue({ version: 6, snapshot: store.working })
    getKernel.mockResolvedValue({ active: 'mihomo', version: '', running: true, since: 0, failures: 0, controlled: true })
    await refreshState()
    expect(getWorking).toHaveBeenCalledOnce()
    expect(store.version).toBe(6)
    expect(store.pending).toHaveLength(1)
  })

  it('还没加载完或管理服务没响应时保持原样', async () => {
    store.loaded = false
    await refreshState()
    expect(getState).not.toHaveBeenCalled()
    store.loaded = true
    getState.mockRejectedValue(new Error('连不上'))
    await refreshState()
    expect(store.version).toBe(5)
    expect(store.pending).toEqual([])
  })
})
