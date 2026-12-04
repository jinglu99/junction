import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { envInfo, login, PASSWORD, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

async function post(api: APIRequestContext, path: string, data: unknown): Promise<string> {
  const r = await api.post(path, { data, headers: { 'If-Match': String(await version(api)) } })
  expect(r.status(), await r.text()).toBe(200)
  return (await r.json()).id
}

/** 经接口准备并应用：订阅、手动选择分组「代理」（DIRECT 和订阅节点，兜底规则走它）、自动测速分组「自动」、一个远程规则集。 */
async function setup(api: APIRequestContext, env: Awaited<ReturnType<typeof envInfo>>) {
  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subOK } })).json()).ok).toBe(true)
  const sub = await post(api, '/api/subscriptions', { name: '机场', url: env.subOK, interval: 3600, enabled: true })
  const proxy = await post(api, '/api/groups', { name: '代理', type: 'select', members: ['DIRECT'], providers: [sub], testUrl: env.testUrl })
  await post(api, '/api/groups', { name: '自动', type: 'url-test', members: [], providers: [sub], testUrl: env.testUrl, testInterval: 300, tolerance: 50 })
  const wk = await (await api.get('/api/working')).json()
  const rules = wk.snapshot.rules.map((r: { type: string } & Record<string, unknown>) => (r.type === 'MATCH' ? { ...r, target: proxy } : r))
  const put = await api.put('/api/rules', { data: rules, headers: { 'If-Match': String(wk.version) } })
  expect(put.status(), await put.text()).toBe(200)
  await post(api, '/api/rulesets', { name: 'local', behavior: 'ipcidr', kind: 'remote', interval: 86400, sources: { mihomo: { url: env.ruleSetURL, format: 'text' } } })
  const applied = await api.post('/api/apply', { data: { message: '订阅、分组和规则集' } })
  expect(await applied.text()).toContain('"ok":true')
}

const card = (page: Page, name: string) => page.locator('.group').filter({ has: page.locator('.gname', { hasText: new RegExp(`^${name}$`) }) })
const nodeTile = (page: Page, group: string) => card(page, group).locator('.opt').filter({ hasText: '测试节点 A' })

test('代理页：切换分组的选择后流量走新出口；自动测速分组可固定和取消；测速出结果；订阅可更新和健康检查', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  await setup(api, env)

  // 登录后页面已经加载过一次；配置是经接口改的，重新加载让页面读到新的工作副本
  await page.goto('/#/proxies')
  await page.reload()
  const proxy = card(page, '代理')
  await expect(proxy.locator('.now')).toBeVisible({ timeout: 10_000 })
  // 内核会保留分组上次的选择（热加载和重启后都在）：先切回 DIRECT 作为起点
  if (!(await proxy.locator('.now').innerText()).includes('DIRECT')) {
    await proxy.locator('.opt').filter({ hasText: 'DIRECT' }).click()
    await expect(page.getByText('「代理」已切换到 DIRECT')).toBeVisible()
  }
  await expect(proxy.locator('.now')).toContainText('DIRECT')

  await nodeTile(page, '代理').click()
  await expect(page.getByText('「代理」已切换到 测试节点 A')).toBeVisible()
  await expect(proxy.locator('.now')).toContainText('测试节点 A')
  const before = (await envInfo(request)).nodeHits
  expect(await probe(request)).toBe(true)
  expect((await envInfo(request)).nodeHits).toBeGreaterThan(before)

  await proxy.getByRole('button', { name: '测速' }).click()
  await expect(page.getByText('「代理」测速完成')).toBeVisible({ timeout: 15_000 })
  await expect(nodeTile(page, '代理').locator('.delay')).toHaveText(/^\d+ ms$/)

  const auto = card(page, '自动')
  if (await auto.locator('.now .el-tag').count()) {
    await auto.locator('.now .el-tag__close').click()
    await expect(page.getByText('「自动」已恢复自动选择')).toBeVisible()
  }
  await nodeTile(page, '自动').click()
  await expect(page.getByText('「自动」已固定使用 测试节点 A')).toBeVisible()
  await expect(auto.locator('.now .el-tag')).toHaveText('已固定')
  await auto.locator('.now .el-tag__close').click()
  await expect(page.getByText('「自动」已恢复自动选择')).toBeVisible()
  await expect(auto.locator('.now .el-tag')).toHaveCount(0)

  await page.locator('.el-radio-button').filter({ hasText: '订阅' }).click()
  const prov = page.locator('.prov').filter({ hasText: '机场' })
  await expect(prov).toContainText('3.0 KB / 10.0 GB')
  await prov.getByRole('button', { name: '立即更新' }).click()
  await expect(page.getByText('「机场」已更新，1 个节点')).toBeVisible()
  await prov.getByRole('button', { name: '健康检查' }).click()
  await expect(page.getByText('「机场」健康检查完成')).toBeVisible({ timeout: 25_000 })
  expect(errors).toEqual([])
})

test('运行规则页：列出内核生效的规则和命中次数；规则集显示条目数并可立即更新', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  await setup(api, env)

  await page.goto('/#/runtime-rules')
  await page.reload()
  const rows = page.locator('.el-table__body tr')
  await expect(rows).toHaveCount(2, { timeout: 10_000 })
  await expect(rows.nth(0)).toContainText('IP-CIDR')
  await expect(rows.nth(0)).toContainText('10.255.0.0/16')
  await expect(rows.nth(0)).toContainText('DIRECT')
  const match = rows.nth(1)
  await expect(match).toContainText('MATCH')
  await expect(match).toContainText('代理')

  // 命中次数由内核统计：经内核再发两个请求后增加
  const hits = match.getByTestId('hits')
  const count = async () => Number((await hits.textContent())?.replace(/,/g, ''))
  const n = await count()
  expect(await probe(request)).toBe(true)
  expect(await probe(request)).toBe(true)
  await expect.poll(count, { timeout: 10_000 }).toBeGreaterThanOrEqual(n + 2)

  await page.locator('.el-radio-button').filter({ hasText: '规则集' }).click()
  const local = page.locator('.el-table__body tr').filter({ hasText: 'local' })
  await expect(local).toContainText('1')
  await local.getByRole('button', { name: '立即更新' }).click()
  await expect(page.getByText('「local」已更新，1 条')).toBeVisible()
  expect(errors).toEqual([])
})
