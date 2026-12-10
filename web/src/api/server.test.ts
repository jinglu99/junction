import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ApplyStep, Rule, Snapshot } from '../types'
import { ApiError, readEvents } from './http'
import { apply, backupFilename, deleteGroup, discard, getState, groupReferences, groupUsesSub, isLoggedIn, login, logout, parseRuleTarget, putRules, reorderGroups, restoreBackup, saveGroup, saveSubscription, setSystemProxy, setTUN, subscriptionPayload, tunLockReason, withoutRules, withRule } from './server'

const rule = (id: string, order: number, type: Rule['type'] = 'DOMAIN', value = `${id}.com`): Rule => ({
  id,
  order,
  type,
  value,
  target: 'DIRECT',
  noResolve: false,
  enabled: true,
  note: '',
})

function stream(text: string, chunk = 7): Response {
  const bytes = new TextEncoder().encode(text)
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (let i = 0; i < bytes.length; i += chunk) c.enqueue(bytes.slice(i, i + chunk))
      c.close()
    },
  })
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

let session: Record<string, string>
let fetchMock: ReturnType<typeof vi.fn>
beforeEach(() => {
  session = {}
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => session[k] ?? null,
    setItem: (k: string, v: string) => (session[k] = v),
    removeItem: (k: string) => delete session[k],
  })
  vi.stubGlobal('location', { hash: '#/rules' })
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

describe('withRule / withoutRules', () => {
  const list = [rule('a', 1), rule('m', 2, 'MATCH', ''), rule('b', 0)]

  it('新规则插到 MATCH 之前并重新编号', () => {
    const next = withRule(list, rule('', 0, 'DOMAIN-SUFFIX', 'x.com'))
    expect(next.map((r) => r.value)).toEqual(['b.com', 'a.com', 'x.com', ''])
    expect(next.map((r) => r.order)).toEqual([1, 2, 3, 4])
    expect(next[2].id).toMatch(/^rule_[0-9a-z]+$/)
  })

  it('新的 MATCH 和不要求插入时放到最后', () => {
    expect(withRule(list, rule('', 0, 'MATCH', '')).at(-1)!.type).toBe('MATCH')
    expect(withRule(list, rule('', 0), false).at(-1)!.value).toBe('.com')
  })

  it('修改已有规则保持位置', () => {
    const next = withRule(list, { ...rule('a', 1), value: 'changed.com' })
    expect(next.map((r) => r.id)).toEqual(['b', 'a', 'm'])
    expect(next[1].value).toBe('changed.com')
  })

  it('删除后重新编号', () => {
    expect(withoutRules(list, ['a']).map((r) => [r.id, r.order])).toEqual([
      ['b', 1],
      ['m', 2],
    ])
  })
})

describe('readEvents', () => {
  it('跨分块解析多行 data 和多个事件', async () => {
    const got: [string, string][] = []
    await readEvents(stream('event: step\ndata: {"a":1}\n\nevent: result\ndata: x\ndata: y\n\ndata: bare\n\n'), (n, d) => got.push([n, d]))
    expect(got).toEqual([
      ['step', '{"a":1}'],
      ['result', 'x\ny'],
      ['message', 'bare'],
    ])
  })
})

describe('请求与错误', () => {
  it('带 If-Match 并返回新版本', async () => {
    fetchMock.mockResolvedValue(json(200, { version: 5 }))
    expect(await putRules(4, [rule('a', 1)])).toBe(5)
    const [path, init] = fetchMock.mock.calls[0]
    expect(path).toBe('/api/rules')
    expect(init.method).toBe('PUT')
    expect(init.headers['If-Match']).toBe('4')
    expect(JSON.parse(init.body)[0].id).toBe('a')
    fetchMock.mockResolvedValue(json(200, { version: 6 }))
    expect(await discard(5)).toBe(6)
  })

  it('409 / 422 转成 ApiError 并带上条目错误', async () => {
    fetchMock.mockResolvedValue(json(422, { code: 'invalid', message: '第 1 条规则的值不能为空', errors: [{ entity: 'rule', id: 'a', message: 'x' }] }))
    const e = await putRules(1, []).catch((x) => x)
    expect(e).toBeInstanceOf(ApiError)
    expect(e.status).toBe(422)
    expect(e.message).toBe('第 1 条规则的值不能为空')
    expect(e.errors[0].id).toBe('a')
  })

  it('非 JSON 错误按状态码提示；网络不通给出中文提示', async () => {
    fetchMock.mockResolvedValue(new Response('bad gateway', { status: 502 }))
    await expect(getState()).rejects.toThrow('请求失败（HTTP 502）')
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))
    await expect(getState()).rejects.toThrow('无法连接管理服务')
  })

  it('登录、401 跳转登录页、退出', async () => {
    fetchMock.mockResolvedValue(json(200, {}))
    await login('pw')
    expect(isLoggedIn()).toBe(true)
    fetchMock.mockResolvedValue(json(401, { code: 'unauthorized', message: '请先登录' }))
    await expect(getState()).rejects.toThrow('请先登录')
    expect(isLoggedIn()).toBe(false)
    expect(location.hash).toBe('#/login?redirect=%2Frules')

    fetchMock.mockResolvedValue(json(401, { code: 'unauthorized', message: '密码错误' }))
    location.hash = '#/login'
    await expect(login('bad')).rejects.toThrow('密码错误')
    expect(location.hash).toBe('#/login')

    session['junction-session'] = '1'
    fetchMock.mockResolvedValue(json(200, {}))
    await logout()
    expect(isLoggedIn()).toBe(false)
  })
})

describe('apply', () => {
  it('按步骤回调并返回结果', async () => {
    fetchMock.mockResolvedValue(
      stream(
        'event: step\ndata: {"step":"render","done":false}\n\nevent: step\ndata: {"step":"render","done":true}\n\n' +
          'event: step\ndata: {"step":"validate","done":false}\n\nevent: result\ndata: {"ok":true,"errors":[],"notices":[],"revision":{"id":3}}\n\n',
      ),
    )
    const steps: string[] = []
    const r = await apply('改规则', (s) => steps.push(s))
    expect(steps).toEqual(['render', 'validate'])
    expect(r.ok).toBe(true)
    expect(r.revision?.id).toBe(3)
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ message: '改规则' })
  })

  it('连接中断没有结果时给出提示；423 抛出', async () => {
    fetchMock.mockResolvedValue(stream('event: step\ndata: {"step":"render","done":false}\n\n'))
    const r = await apply('', () => {})
    expect(r.ok).toBe(false)
    expect(r.errors[0].message).toContain('结果未知')
    fetchMock.mockResolvedValue(json(423, { code: 'locked', message: '正在应用中，请稍候' }))
    await expect(apply('', () => {})).rejects.toMatchObject({ status: 423 })
  })
})

describe('分组', () => {
  it('没有 id 时新建（POST），有 id 时修改（PUT）', async () => {
    const g = { id: '', name: '香港', type: 'select' as const, members: ['DIRECT'], providers: [], order: 0 }
    fetchMock.mockResolvedValue(json(200, { version: 3, id: 'g_abc' }))
    expect(await saveGroup(2, g)).toEqual({ version: 3, id: 'g_abc' })
    expect(fetchMock.mock.calls[0][0]).toBe('/api/groups')
    expect(fetchMock.mock.calls[0][1].method).toBe('POST')
    fetchMock.mockResolvedValue(json(200, { version: 4 }))
    expect(await saveGroup(3, { ...g, id: 'g/1' })).toEqual({ version: 4, id: 'g/1' })
    expect(fetchMock.mock.calls[1][0]).toBe('/api/groups/g%2F1')
    expect(fetchMock.mock.calls[1][1].method).toBe('PUT')
    fetchMock.mockResolvedValue(json(200, { version: 5 }))
    expect(await reorderGroups(4, ['b', 'a'])).toBe(5)
    expect(JSON.parse(fetchMock.mock.calls[2][1].body)).toEqual(['b', 'a'])
    fetchMock.mockResolvedValue(json(200, { version: 6 }))
    expect(await deleteGroup(5, 'g1')).toBe(6)
    expect(fetchMock.mock.calls[3][1].method).toBe('DELETE')
  })

  it('统计引用', () => {
    const s = {
      subscriptions: [{ id: 's', name: '机场', url: '', interval: 0, enabled: true, viaGroup: 'g1', dialerGroup: 'g1' }],
      groups: [{ id: 'g2', name: '外层', type: 'select', members: ['g1'], providers: [], order: 0 }],
      ruleSets: [{ id: 'r', name: 'cn', behavior: 'domain', kind: 'remote', viaGroup: 'g1' }],
      rules: [rule('a', 1)].map((r) => ({ ...r, target: 'g1' })),
    } as unknown as Snapshot
    expect(groupReferences(s, 'g1')).toEqual(['分组「外层」', '规则 DOMAIN,a.com', '订阅「机场」的拉取分组', '订阅「机场」的前置代理', '规则集「cn」的拉取分组'])
    expect(groupReferences(s, 'none')).toEqual([])
  })
})

describe('parseRuleTarget', () => {
  it('域名、IPv4、IPv6（带方括号），端口不填按 443', () => {
    expect(parseRuleTarget('api.anthropic.com')).toEqual({ host: 'api.anthropic.com', port: 443 })
    expect(parseRuleTarget('  a.com:8443 ')).toEqual({ host: 'a.com', port: 8443 })
    expect(parseRuleTarget('1.2.3.4')).toEqual({ host: '1.2.3.4', port: 443 })
    expect(parseRuleTarget('[2001:db8::1]:443')).toEqual({ host: '2001:db8::1', port: 443 })
    expect(parseRuleTarget('[::1]')).toEqual({ host: '::1', port: 443 })
    expect(parseRuleTarget('2001:db8::1')).toEqual({ host: '2001:db8::1', port: 443 })
    expect(parseRuleTarget('[2001:db8::1]:53')).toEqual({ host: '2001:db8::1', port: 53 })
  })

  it('不合法的输入给出原因', () => {
    expect(parseRuleTarget('')).toBe('请输入要测试的域名或 IP')
    expect(parseRuleTarget('  ')).toBe('请输入要测试的域名或 IP')
    expect(parseRuleTarget('https://a.com')).toBe('只填域名或 IP，不要带 http:// 和路径')
    expect(parseRuleTarget('a.com/path')).toBe('只填域名或 IP，不要带 http:// 和路径')
    expect(parseRuleTarget('a.com:abc')).toBe('端口应为数字')
    expect(parseRuleTarget('a.com:0')).toBe('端口应在 1–65535 之间')
    expect(parseRuleTarget('a.com:70000')).toBe('端口应在 1–65535 之间')
    expect(parseRuleTarget('[::1')).toBe('IPv6 地址请用方括号括起来，例如 [2001:db8::1]:443')
    expect(parseRuleTarget('[::1]:abc')).toBe('IPv6 地址请用方括号括起来，例如 [2001:db8::1]:443')
    // 不带方括号的 IPv6 整段是地址，后面的数字不会被当成端口
    expect(parseRuleTarget('::1:443')).toEqual({ host: '::1:443', port: 443 })
  })
})

describe('备份', () => {
  it('backupFilename 取响应头里的文件名，没有时用默认的', () => {
    expect(backupFilename('attachment; filename="junction-backup-20261203-101500.db"')).toBe('junction-backup-20261203-101500.db')
    expect(backupFilename('attachment')).toBe('junction-backup.db')
    expect(backupFilename(null)).toBe('junction-backup.db')
  })

  it('restoreBackup 用 multipart 上传文件，按事件流回报步骤', async () => {
    fetchMock.mockResolvedValue(
      stream(
        'event: step\ndata: {"step":"render","done":false}\n\nevent: step\ndata: {"step":"render","done":true}\n\nevent: result\ndata: {"ok":true,"errors":[],"notices":[],"revision":{"id":3,"createdAt":1,"message":"初始化","snapshotHash":"h"}}\n\n',
      ),
    )
    const steps: ApplyStep[] = []
    const file = new File(['abc'], 'junction-backup.db')
    const res = await restoreBackup(file, (s) => steps.push(s))
    expect(res.ok).toBe(true)
    expect(res.revision?.id).toBe(3)
    expect(steps).toEqual(['render'])
    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(path).toBe('/api/backup/restore')
    expect(init.method).toBe('POST')
    // Content-Type 由浏览器设置（带分界符），不按 JSON 发
    expect(init.headers).toEqual({})
    expect(init.body).toBeInstanceOf(FormData)
    expect((init.body as FormData).get('file')).toBe(file)
  })

  it('检查没通过时抛出原因；连接中断时结果未知', async () => {
    fetchMock.mockResolvedValue(json(422, { code: 'not_backup', message: '不是 Junction 的备份文件' }))
    await expect(restoreBackup(new File(['x'], 'a.db'), () => {})).rejects.toMatchObject({ status: 422, message: '不是 Junction 的备份文件' })

    fetchMock.mockResolvedValue(stream('event: step\ndata: {"step":"render","done":false}\n\n'))
    const res = await restoreBackup(new File(['x'], 'a.db'), () => {})
    expect(res.ok).toBe(false)
    expect(res.errors[0]?.message).toContain('连接中断')
  })
})

describe('桌面版会话', () => {
  it('带 ?desktop=1 进来时记下已登录和桌面版', async () => {
    const { isDesktop, takeDesktopSession } = await import('./http')
    expect(takeDesktopSession('?other=1')).toBe(false)
    expect(isLoggedIn()).toBe(false)
    expect(isDesktop()).toBe(false)
    expect(takeDesktopSession('?desktop=1')).toBe(true)
    expect(isLoggedIn()).toBe(true)
    expect(isDesktop()).toBe(true)
  })
})

describe('groupUsesSub', () => {
  const s = {
    groups: [
      { id: 'hk', name: '香港', type: 'select', members: [], providers: ['s1'], order: 0 },
      { id: 'auto', name: '自动', type: 'select', members: ['hk', 'loop'], providers: [], order: 1 },
      { id: 'loop', name: '环', type: 'select', members: ['auto'], providers: [], order: 2 },
      { id: 'other', name: '其他', type: 'select', members: ['DIRECT'], providers: ['s2'], order: 3 },
    ],
  } as unknown as Snapshot

  it('直接、经子分组包含本订阅都算循环，分组互相引用不死循环', () => {
    expect(groupUsesSub(s, 'hk', 's1')).toBe(true)
    expect(groupUsesSub(s, 'auto', 's1')).toBe(true)
    expect(groupUsesSub(s, 'loop', 's1')).toBe(true)
    expect(groupUsesSub(s, 'other', 's1')).toBe(false)
    expect(groupUsesSub(s, 'gone', 's1')).toBe(false)
  })
})

describe('subscriptionPayload', () => {
  const base = { id: 's', name: '自建', url: 'https://x', interval: 3600, enabled: true, viaGroup: 'g1', content: 'socks5://1.2.3.4:1080' }

  it('手动订阅去掉地址、更新间隔和拉取分组', () => {
    expect(subscriptionPayload({ ...base, kind: 'manual' })).toEqual({ ...base, kind: 'manual', url: '', interval: 0, viaGroup: undefined })
  })

  it('远程订阅去掉内容', () => {
    expect(subscriptionPayload(base)).toEqual({ ...base, kind: undefined, content: undefined })
  })

  it('保存时按来源提交', async () => {
    fetchMock.mockResolvedValue(json(200, { version: 3, id: 's_1' }))
    await saveSubscription(2, { ...base, id: '', kind: 'manual' })
    const body = JSON.parse(fetchMock.mock.calls[0][1].body)
    expect(body).toMatchObject({ kind: 'manual', url: '', interval: 0, content: base.content })
    expect(body.viaGroup).toBeUndefined()
  })
})

describe('快捷开关', () => {
  it('TUN 走只改 TUN 并应用的接口，系统代理走桌面接口', async () => {
    fetchMock.mockResolvedValue(json(200, {}))
    await setTUN(true)
    await setSystemProxy(false)
    expect(fetchMock.mock.calls[0][0]).toContain('/api/tun')
    expect(fetchMock.mock.calls[0][1]).toMatchObject({ method: 'PUT', body: '{"enabled":true}' })
    expect(fetchMock.mock.calls[1][0]).toContain('/api/desktop/system-proxy')
    expect(fetchMock.mock.calls[1][1]).toMatchObject({ method: 'PUT', body: '{"enabled":false}' })
  })
  it('TUN 开关置灰的原因', () => {
    expect(tunLockReason({ tunSupported: true, pending: 0, tun: false })).toBe('')
    expect(tunLockReason({ tunSupported: true, pending: 2, tun: false })).toContain('2 处修改未应用')
    expect(tunLockReason({ tunSupported: false, pending: 0, tun: false })).toContain('docker')
    // docker 部署下开着 TUN 时仍允许关掉
    expect(tunLockReason({ tunSupported: false, pending: 0, tun: true })).toBe('')
  })
})
