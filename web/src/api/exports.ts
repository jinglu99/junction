import { IP_RULE_TYPES, RULE_TYPES, type ExportLink, type ExportRule, type Group, type PublicAccess, type PublicAccessInfo, type PublicCheckResult, type RuleSet } from '../types'
import { request, send } from './http'

export interface ExportPreview {
  revisionId: number
  config: string
}

export interface ExportPatch {
  name?: string
  includeTun?: boolean
  allowPublic?: boolean
  /** 空字符串表示改回照常导出订阅节点 */
  viaInbound?: string
  rules?: ExportRule[]
  /** 空字符串表示沿用主规则 */
  matchTarget?: string
  withNodes?: boolean
  ownRules?: boolean
}

export interface ExportOptions {
  name: string
  includeTun: boolean
  viaInbound: string
  rules: ExportRule[]
  matchTarget: string
  withNodes: boolean
  ownRules: boolean
}

export interface MainRulesCopy {
  rules: ExportRule[]
  matchTarget: string
}

/** 额外规则和兜底的特殊目标：经家里上网时指向「家里」节点 */
export const HOME_TARGET = 'HOME'

export const EXPORT_RULE_TYPES = RULE_TYPES.filter((t): t is ExportRule['type'] => t !== 'MATCH')

export interface TargetOption {
  value: string
  label: string
}

/** 规则可选的目标：经家里上网时多一个「家里」；只经家里时不导出分组，不能选分组 */
export function exportTargetOptions(groups: Group[], viaHome: boolean, withGroups = true): TargetOption[] {
  return [
    ...(viaHome ? [{ value: HOME_TARGET, label: '家里' }] : []),
    { value: 'DIRECT', label: '直连（DIRECT）' },
    { value: 'REJECT', label: '拒绝（REJECT）' },
    ...(withGroups ? groups.map((g) => ({ value: g.id, label: `分组：${g.name}` })) : []),
  ]
}

/** 目标的显示名；找不到时说明已失效 */
export function exportTargetLabel(target: string, groups: Group[]): string {
  if (target === HOME_TARGET) return '家里'
  if (target === 'DIRECT') return '直连'
  if (target === 'REJECT') return '拒绝'
  return groups.find((g) => g.id === target)?.name ?? '（分组已删除）'
}

/** 保存前整理：去掉值两端空白，非 IP 类规则不带 no-resolve */
export function cleanExportRules(rules: ExportRule[]): ExportRule[] {
  return rules.map((r) => ({
    ...r,
    value: r.value.trim(),
    note: r.note.trim(),
    noResolve: IP_RULE_TYPES.includes(r.type) && r.noResolve,
  }))
}

/** 页面上显示的规则文本，与导出的写法一致 */
export function exportRuleText(r: ExportRule, groups: Group[], ruleSets: RuleSet[]): string {
  const value = r.type === 'RULE-SET' ? (ruleSets.find((x) => x.id === r.value)?.name ?? '（规则集已删除）') : r.value
  return `${r.type},${value},${exportTargetLabel(r.target, groups)}`
}

export const listExports = () => request<ExportLink[]>('GET', '/api/exports')

export const createExport = (opts: ExportOptions) => request<ExportLink>('POST', '/api/exports', opts)

export const updateExport = (id: string, patch: ExportPatch) =>
  request<ExportLink>('PUT', `/api/exports/${encodeURIComponent(id)}`, patch)

/** 把主规则按上网方式换算成独立规则（不保存），供「从主规则复制」 */
export const copyMainRules = (viaInbound: string, withNodes: boolean) =>
  request<MainRulesCopy>('GET', `/api/exports/main-rules?viaInbound=${encodeURIComponent(viaInbound)}${withNodes ? '&withNodes=1' : ''}`)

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

export const getPublicAccess = () => request<PublicAccessInfo>('GET', '/api/public-access')

export const putPublicAccess = (p: PublicAccess) => request<PublicAccessInfo>('PUT', '/api/public-access', p)

export const testPublicAccess = () => request<PublicCheckResult>('POST', '/api/public-access/test')

/** 构造公网订阅地址；没开启公网访问或没填公网地址时为空。 */
export function publicSubUrl(p: PublicAccess, token: string): string {
  return p.enabled && p.baseUrl ? `${p.baseUrl.replace(/\/$/, '')}/sub/${token}` : ''
}

/** 保存前在页面上即时提示的格式问题（以服务端校验为准）。 */
export function validatePublicAccess(p: PublicAccess): string[] {
  const errs: string[] = []
  const base = p.baseUrl.trim()
  if ((p.enabled || base) && !/^https:\/\/[^/\s?#@]+\/?$/i.test(base)) {
    errs.push('公网地址必须是 https:// 开头、不带路径的地址，例如 https://sub.example.com')
  }
  if (!/^(\d{1,3}(\.\d{1,3}){3}|\[[0-9a-f:.]+\])?:\d{1,5}$/i.test(p.listen.trim())) {
    errs.push('订阅端口监听地址格式为 IP:端口，例如 127.0.0.1:8081')
  }
  for (const t of p.trustedProxies) {
    if (!/^[0-9a-f.:]+(\/\d{1,3})?$/i.test(t.trim())) errs.push(`受信任的反向代理「${t}」不是 IP 或网段`)
  }
  return errs
}

export type ProxySampleKind = 'caddy' | 'nginx' | 'cloudflared'

/** 按公网地址和订阅端口生成反向代理配置示例；监听在全部地址上时用 lanHost 作为转发目标。 */
export function proxySample(kind: ProxySampleKind, baseUrl: string, listen: string, lanHost: string): string {
  const host = baseUrl.trim().replace(/^https?:\/\//, '').replace(/[/:].*$/, '') || 'sub.example.com'
  const m = /^(.*):(\d+)$/.exec(listen.trim())
  const port = m?.[2] ?? '8081'
  const ip = m?.[1] ?? '127.0.0.1'
  const up = `${['', '0.0.0.0', '[::]'].includes(ip) ? lanHost : ip}:${port}`
  if (kind === 'caddy') return `${host} {\n    reverse_proxy ${up}\n}`
  if (kind === 'nginx') {
    return [
      'server {',
      '    listen 443 ssl;',
      `    server_name ${host};`,
      '    # ssl_certificate / ssl_certificate_key ...',
      '',
      '    location /sub/ {',
      `        proxy_pass http://${up};`,
      '        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;',
      '    }',
      '    location / { return 404; }',
      '}',
    ].join('\n')
  }
  return [
    '# ~/.cloudflared/config.yml（无需公网 IP 和端口映射）',
    'tunnel: <隧道 ID>',
    'credentials-file: /root/.cloudflared/<隧道 ID>.json',
    'ingress:',
    `  - hostname: ${host}`,
    `    service: http://${up}`,
    '  - service: http_status:404',
  ].join('\n')
}
