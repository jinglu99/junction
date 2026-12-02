/** 手动（inline）规则集：与内核无关的条目写法、校验、翻译和匹配 */
import type { RuleSetBehavior } from '../types'

export const CLASSICAL_TYPES = ['DOMAIN', 'DOMAIN-SUFFIX', 'DOMAIN-KEYWORD', 'DOMAIN-REGEX', 'IP-CIDR', 'IP-CIDR6', 'SRC-IP-CIDR', 'DST-PORT', 'PROCESS-NAME'] as const

export const INLINE_HELP: Record<RuleSetBehavior, string[]> = {
  domain: ['example.com        精确匹配这个域名', '+.example.com      匹配 example.com 及其所有子域名', '# 开头为注释，空行忽略'],
  ipcidr: ['10.0.0.0/8         IPv4 网段', '2001:db8::/32      IPv6 网段', '1.2.3.4            单个 IP，自动补成 /32'],
  classical: ['DOMAIN-SUFFIX,example.com', 'DOMAIN-KEYWORD,tracker', 'IP-CIDR,1.2.3.0/24,no-resolve', 'DST-PORT,6881-6889', 'PROCESS-NAME,Telegram'],
}

const DOMAIN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/i
const CIDR4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(\/(\d{1,2}))?$/
const CIDR6 = /^[0-9a-f:]+(\/\d{1,3})?$/i

export interface InlineIssue {
  line: number
  message: string
}

function lines(entries: string[]) {
  return entries.map((raw, i) => ({ raw, text: raw.trim(), line: i + 1 })).filter((x) => x.text && !x.text.startsWith('#'))
}

function checkCidr(v: string): string {
  const m = CIDR4.exec(v)
  if (m) {
    if (m.slice(1, 5).some((x) => +x > 255) || (m[6] !== undefined && +m[6] > 32)) return `「${v}」不是合法的 IPv4 网段`
    return ''
  }
  if (v.includes(':') && CIDR6.test(v)) return ''
  return `「${v}」不是合法的 IP 或网段`
}

export function normalizeCidr(v: string): string {
  if (v.includes('/')) return v
  return v.includes(':') ? `${v}/128` : `${v}/32`
}

export function validateInline(behavior: RuleSetBehavior, entries: string[]): InlineIssue[] {
  const issues: InlineIssue[] = []
  const items = lines(entries)
  if (!items.length) issues.push({ line: 0, message: '至少需要一条有效条目' })
  for (const { text, line } of items) {
    if (behavior === 'domain') {
      const d = text.startsWith('+.') ? text.slice(2) : text
      if (!DOMAIN.test(d)) issues.push({ line, message: `「${text}」不是合法的域名，写法为 example.com 或 +.example.com` })
    } else if (behavior === 'ipcidr') {
      const e = checkCidr(text)
      if (e) issues.push({ line, message: e })
    } else {
      const parts = text.split(',').map((x) => x.trim())
      const [type, value, opt] = parts
      if (!(CLASSICAL_TYPES as readonly string[]).includes(type)) {
        issues.push({ line, message: `不支持的类型「${type}」，可用：${CLASSICAL_TYPES.join(' / ')}` })
        continue
      }
      if (!value) issues.push({ line, message: `「${text}」缺少值` })
      else if (type === 'IP-CIDR' || type === 'IP-CIDR6' || type === 'SRC-IP-CIDR') {
        const e = checkCidr(value)
        if (e) issues.push({ line, message: e })
      } else if (type === 'DST-PORT' && !/^\d+(-\d+)?$/.test(value)) issues.push({ line, message: `「${value}」不是合法的端口或端口范围` })
      else if (type === 'DOMAIN-REGEX') {
        try {
          new RegExp(value)
        } catch {
          issues.push({ line, message: `「${value}」不是合法的正则表达式` })
        }
      }
      if (opt && opt !== 'no-resolve') issues.push({ line, message: `未知选项「${opt}」，只支持 no-resolve` })
    }
  }
  return issues
}

export function inlineCount(entries: string[]) {
  return lines(entries).length
}

/** mihomo：payload 原样写入（单个 IP 补齐前缀长度） */
export function toMihomoPayload(behavior: RuleSetBehavior, entries: string[]): string[] {
  return lines(entries).map(({ text }) => (behavior === 'ipcidr' ? normalizeCidr(text) : text))
}

const SB_FIELD: Record<string, string> = {
  DOMAIN: 'domain',
  'DOMAIN-SUFFIX': 'domain_suffix',
  'DOMAIN-KEYWORD': 'domain_keyword',
  'DOMAIN-REGEX': 'domain_regex',
  'IP-CIDR': 'ip_cidr',
  'IP-CIDR6': 'ip_cidr',
  'SRC-IP-CIDR': 'source_ip_cidr',
  'PROCESS-NAME': 'process_name',
}

/** sing-box：翻译为 headless rules */
export function toSingboxRules(behavior: RuleSetBehavior, entries: string[]): Record<string, unknown>[] {
  const items = lines(entries).map((x) => x.text)
  if (behavior === 'domain') {
    const domain = items.filter((x) => !x.startsWith('+.'))
    const suffix = items.filter((x) => x.startsWith('+.')).map((x) => x.slice(2))
    return [{ ...(domain.length ? { domain } : {}), ...(suffix.length ? { domain_suffix: suffix } : {}) }]
  }
  if (behavior === 'ipcidr') return [{ ip_cidr: items.map(normalizeCidr) }]
  return items.map((x) => {
    const [type, value] = x.split(',').map((v) => v.trim())
    if (type === 'DST-PORT') return value.includes('-') ? { port_range: [value.replace('-', ':')] } : { port: [Number(value)] }
    return { [SB_FIELD[type]]: [type.includes('CIDR') ? normalizeCidr(value) : value] }
  })
}

const suffixOf = (host: string, d: string) => host === d || host.endsWith(`.${d}`)

function ipIn(ip: string, cidr: string): boolean {
  const [net, bitsS] = normalizeCidr(cidr).split('/')
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || !/^\d+\.\d+\.\d+\.\d+$/.test(net)) return false
  const bits = Number(bitsS)
  const toN = (x: string) => x.split('.').reduce((a, b) => (a << 8) + Number(b), 0) >>> 0
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0
  return (toN(ip) & mask) === (toN(net) & mask)
}

/** demo 中的命中模拟 */
export function matchInline(behavior: RuleSetBehavior, entries: string[], host: string, ip: () => string, port: number, allowResolve: boolean): boolean {
  const isIp = /^\d+\.\d+\.\d+\.\d+$/.test(host)
  for (const { text } of lines(entries)) {
    if (behavior === 'domain') {
      if (isIp) continue
      if (text.startsWith('+.') ? suffixOf(host, text.slice(2).toLowerCase()) : host === text.toLowerCase()) return true
    } else if (behavior === 'ipcidr') {
      if ((isIp || allowResolve) && ipIn(isIp ? host : ip(), text)) return true
    } else {
      const [type, value, opt] = text.split(',').map((v) => v.trim())
      const v = value.toLowerCase()
      switch (type) {
        case 'DOMAIN':
          if (!isIp && host === v) return true
          break
        case 'DOMAIN-SUFFIX':
          if (!isIp && suffixOf(host, v)) return true
          break
        case 'DOMAIN-KEYWORD':
          if (!isIp && host.includes(v)) return true
          break
        case 'DOMAIN-REGEX':
          if (!isIp && new RegExp(value).test(host)) return true
          break
        case 'IP-CIDR':
          if ((isIp || opt !== 'no-resolve') && ipIn(isIp ? host : ip(), value)) return true
          break
        case 'DST-PORT': {
          const [a, b] = value.split('-').map(Number)
          if (b ? port >= a && port <= b : port === a) return true
          break
        }
      }
    }
  }
  return false
}
