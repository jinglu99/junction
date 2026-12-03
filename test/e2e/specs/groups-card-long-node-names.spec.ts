import { expect, test, type APIRequestContext } from '@playwright/test'
import { envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function post(api: APIRequestContext, path: string, data: unknown): Promise<string> {
  const version = (await (await api.get('/api/working')).json()).version
  const r = await api.post(path, { data, headers: { 'If-Match': String(version) } })
  expect(r.status(), await r.text()).toBe(200)
  return (await r.json()).id
}

test('分组卡片：节点名很长且没有空格时，卡片不被撑宽', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subOK } })).json()).ok).toBe(true)
  const sub = await post(api, '/api/subscriptions', { name: 'jms', url: env.subOK, interval: 3600, enabled: true })
  await post(api, '/api/groups', { name: 'proxy', type: 'select', members: [], providers: [sub] })

  const nodes = [62288, 443, 443, 443].map((port, i) => ({ name: `JMS-398666@c71s${i + 1}.portablesubmarines.com:${port}`, type: 'ss', subscription: sub }))
  await page.route('**/api/groups/preview', (route) => route.fulfill({ json: { nodes, missing: [] } }))
  await page.goto('/#/groups')
  await page.reload()
  const card = page.locator('.gcard').filter({ hasText: 'proxy' })
  await expect(card).toContainText('4 个')

  expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  await api.dispose()
  expect(errors).toEqual([])
})
