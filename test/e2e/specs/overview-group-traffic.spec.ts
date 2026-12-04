import { expect, test, type APIRequestContext } from '@playwright/test'
import { hold, holding, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// hold 建立的连接在内核里一直开着，重置测试环境也不会断开：结束时断开，免得留到后面的用例里
test.afterEach(async ({ playwright, baseURL, request }) => {
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  expect((await api.delete('/kernel/connections')).status()).toBeLessThan(300)
  await expect.poll(() => holding(request), { timeout: 10_000 }).toBe(false)
  await api.dispose()
})

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

async function post(api: APIRequestContext, path: string, data: unknown): Promise<string> {
  const r = await api.post(path, { data, headers: { 'If-Match': String(await version(api)) } })
  expect(r.status(), await r.text()).toBe(200)
  return (await r.json()).id
}

/** 两层分组：兜底规则走「外层」，「外层」选「内层」，「内层」选 DIRECT。 */
async function nestedGroups(api: APIRequestContext) {
  const inner = await post(api, '/api/groups', { name: '内层', type: 'select', members: ['DIRECT'], providers: [] })
  const outer = await post(api, '/api/groups', { name: '外层', type: 'select', members: [inner], providers: [] })
  const wk = await (await api.get('/api/working')).json()
  const rules = wk.snapshot.rules.map((r: { type: string } & Record<string, unknown>) => (r.type === 'MATCH' ? { ...r, target: outer } : r))
  const put = await api.put('/api/rules', { data: rules, headers: { 'If-Match': String(wk.version) } })
  expect(put.status(), await put.text()).toBe(200)
  const applied = await api.post('/api/apply', { data: { message: '嵌套分组' } })
  expect(await applied.text()).toContain('"ok":true')
}

test('概览页：分组流量计入嵌套分组的每一层，直连单独列为未经分组，可切换统计范围', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })

  // 初始配置兜底走 DIRECT：这条连接不经过任何分组
  await hold(request)
  await nestedGroups(api)
  await hold(request)

  await page.goto('/#/overview')
  const card = page.locator('.gt')
  const row = (name: string) => card.locator('[data-test="group-traffic-row"]').filter({ hasText: name })
  // 后台每 2 秒读一次连接，卡片每 10 秒刷新一次
  await expect(async () => {
    await page.reload()
    for (const name of ['外层', '内层', '未经分组']) await expect(row(name)).toContainText(/\d+(\.\d+)? (B|KB)/, { timeout: 2000 })
  }).toPass({ timeout: 30_000 })
  await expect(card).toContainText('各分组相加会超过合计')

  await card.locator('.el-radio-button').filter({ hasText: '近 7 天' }).click()
  await expect(card.locator('.el-radio-button.is-active')).toHaveText('近 7 天')
  await expect(card.locator('.card-title')).toContainText(/自 \d{4}-\d{2}-\d{2} 起/)
  await expect(row('外层')).toBeVisible()
  expect(errors).toEqual([])
})
