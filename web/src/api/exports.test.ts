import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createExport, deleteExport, downloadExport, exportFilename, lanSubUrl, listExports, maskSubUrl, previewExport, resetExportToken, updateExport } from './exports'

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

let fetchMock: ReturnType<typeof vi.fn>
beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => '1', setItem: () => {}, removeItem: () => {} })
  vi.stubGlobal('location', { origin: 'http://192.168.1.10:8080', hash: '#/exports' })
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

describe('导出链接与订阅地址工具函数', () => {
  it('构造局域网订阅地址并正确对 token 打码', () => {
    const token = 'k7Qe2xV9mTzR4pLa8sWc1nYb6uHd3gJf'
    const url = lanSubUrl(token, 'http://192.168.1.10:8080/')
    expect(url).toBe(`http://192.168.1.10:8080/sub/${token}`)
    expect(maskSubUrl(url, token)).toBe('http://192.168.1.10:8080/sub/k7Qe…3gJf')
    expect(maskSubUrl('http://192.168.1.10:8080/sub/short', 'short')).toBe('http://192.168.1.10:8080/sub/****')
    expect(maskSubUrl('http://192.168.1.10:8080/sub/x', '')).toBe('http://192.168.1.10:8080/sub/x')
  })

  it('解析下载文件名', () => {
    expect(exportFilename('attachment; filename="Junction.yaml"')).toBe('Junction.yaml')
    expect(exportFilename('attachment; filename=custom.yaml')).toBe('custom.yaml')
    expect(exportFilename(null)).toBe('Junction.yaml')
  })
})

describe('导出接口请求', () => {
  it('增删改查、重置与预览参数正确', async () => {
    fetchMock.mockResolvedValueOnce(json(200, []))
    expect(await listExports()).toEqual([])
    expect(fetchMock.mock.calls[0][0]).toBe('/api/exports')

    const sample = {
      id: 'exp_1',
      name: '手机',
      token: 'k7Qe2xV9mTzR4pLa8sWc1nYb6uHd3gJf',
      includeTun: false,
      allowPublic: false,
      createdAt: 1,
      lastFetchedAt: 0,
      fetchCount: 0,
      publicFetchCount: 0,
    }
    fetchMock.mockResolvedValueOnce(json(200, sample))
    expect(await createExport('手机', false)).toEqual(sample)
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ name: '手机', includeTun: false })

    fetchMock.mockResolvedValueOnce(json(200, { ...sample, includeTun: true }))
    await updateExport('exp_1', { includeTun: true })
    expect(fetchMock.mock.calls[2][0]).toBe('/api/exports/exp_1')
    expect(fetchMock.mock.calls[2][1].method).toBe('PUT')

    fetchMock.mockResolvedValueOnce(json(200, sample))
    await resetExportToken('exp_1')
    expect(fetchMock.mock.calls[3][0]).toBe('/api/exports/exp_1/reset-token')

    fetchMock.mockResolvedValueOnce(json(200, { revisionId: 2, config: 'mixed-port: 7890\n' }))
    await previewExport('exp_1', false)
    expect(fetchMock.mock.calls[4][0]).toBe('/api/exports/exp_1/preview')

    fetchMock.mockResolvedValueOnce(json(200, { revisionId: 2, config: 'mixed-port: 7890\n' }))
    await previewExport('exp_1', true)
    expect(fetchMock.mock.calls[5][0]).toBe('/api/exports/exp_1/preview?reveal=1')

    fetchMock.mockResolvedValueOnce(json(200, {}))
    await deleteExport('exp_1')
    expect(fetchMock.mock.calls[6][1].method).toBe('DELETE')
  })

  it('下载文件触发浏览器保存', async () => {
    const clicked = vi.fn()
    vi.stubGlobal('URL', { createObjectURL: () => 'blob:mock', revokeObjectURL: vi.fn() })
    vi.stubGlobal('window', { setTimeout: vi.fn() })
    vi.stubGlobal('document', {
      createElement: () => ({ href: '', download: '', click: clicked }),
    })
    fetchMock.mockResolvedValueOnce(
      new Response('mixed-port: 7890\n', {
        status: 200,
        headers: { 'Content-Disposition': 'attachment; filename="Junction.yaml"' },
      }),
    )
    expect(await downloadExport('exp_1')).toBe('Junction.yaml')
    expect(clicked).toHaveBeenCalledOnce()
  })
})
