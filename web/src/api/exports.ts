import type { ExportLink } from '../types'
import { request, send } from './http'

export interface ExportPreview {
  revisionId: number
  config: string
}

export interface ExportPatch {
  name?: string
  includeTun?: boolean
  allowPublic?: boolean
}

export const listExports = () => request<ExportLink[]>('GET', '/api/exports')

export const createExport = (name: string, includeTun: boolean) =>
  request<ExportLink>('POST', '/api/exports', { name, includeTun })

export const updateExport = (id: string, patch: ExportPatch) =>
  request<ExportLink>('PUT', `/api/exports/${encodeURIComponent(id)}`, patch)

export const resetExportToken = (id: string) =>
  request<ExportLink>('POST', `/api/exports/${encodeURIComponent(id)}/reset-token`)

export const deleteExport = (id: string) =>
  request<void>('DELETE', `/api/exports/${encodeURIComponent(id)}`)

export const previewExport = (id: string, reveal = false) =>
  request<ExportPreview>('GET', `/api/exports/${encodeURIComponent(id)}/preview${reveal ? '?reveal=1' : ''}`)

/** 解析导出下载响应头里的文件名，默认 Junction.yaml。 */
export function exportFilename(disposition: string | null): string {
  return /filename="?([^";]+)"?/.exec(disposition ?? '')?.[1] ?? 'Junction.yaml'
}

/** 下载指定导出链接的客户端配置文件（含真实订阅地址），返回文件名。 */
export async function downloadExport(id: string): Promise<string> {
  const resp = await send('GET', `/api/exports/${encodeURIComponent(id)}/download`)
  const name = exportFilename(resp.headers.get('Content-Disposition'))
  const url = URL.createObjectURL(await resp.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  return name
}

/** 构造局域网订阅地址（同源管理端口上的 /sub/<token>）。 */
export function lanSubUrl(token: string, origin = window.location.origin): string {
  return `${origin.replace(/\/$/, '')}/sub/${token}`
}

/** 在界面展示时对订阅链接里的 token 打码（只留头尾各 4 位）。 */
export function maskSubUrl(url: string, token: string): string {
  if (!token) return url
  const masked = token.length < 12 ? '****' : `${token.slice(0, 4)}…${token.slice(-4)}`
  return url.replace(token, masked)
}
