import { expect, test, type APIRequestContext } from '@playwright/test'
import { bar, envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

async function post(api: APIRequestContext, path: string, data: unknown): Promise<string> {
  const r = await api.post(path, { data, headers: { 'If-Match': String(await version(api)) } })
  expect(r.status(), await r.text()).toBe(200)
  return (await r.json()).id
}

// 所有规则都是直连：经内核代理端口下载会走 DIRECT；严格经分组时连接必须经过订阅里的节点
test('经分组拉取：规则全是直连时，规则集仍经所选分组的节点下载', async ({ page, request, playwright, baseURL }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })

  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subOK } })).json()).ok).toBe(true)
  const sub = await post(api, '/api/subscriptions', { name: '机场', url: env.subOK, interval: 3600, enabled: true })
  const group = await post(api, '/api/groups', { name: '节点', type: 'select', members: [], providers: [sub] })
  expect(await (await api.post('/api/apply', { data: { message: '订阅和分组' } })).text()).toContain('"ok":true')

  await post(api, '/api/rulesets', {
    name: 'local', behavior: 'ipcidr', kind: 'remote', interval: 86400, viaGroup: group,
    sources: { mihomo: { url: env.ruleSetURL, format: 'text' } },
  })
  const before = (await envInfo(request)).nodeHits
  await page.reload()
  await expect(bar(page)).toContainText('1 处修改未应用')
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText('已生效 · 版本 #3')).toBeVisible({ timeout: 30_000 })
  expect((await envInfo(request)).nodeHits).toBeGreaterThan(before)
  expect(errors).toEqual([])
})
