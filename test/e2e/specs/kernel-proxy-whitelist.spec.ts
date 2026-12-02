import { expect, test } from '@playwright/test'
import { login, PASSWORD, reset } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('/kernel/* 白名单：需要登录、放行查询、拦截重载和升级、PATCH 只允许 mode 和 log-level', async ({ playwright, baseURL }) => {
  test.skip(test.info().project.name === 'mobile', '接口用例只跑一次')
  const anon = await playwright.request.newContext({ baseURL })
  expect((await anon.get('/kernel/version')).status()).toBe(401)

  const api = await playwright.request.newContext({ baseURL })
  expect((await api.post('/api/login', { data: { password: PASSWORD } })).status()).toBe(200)

  const v = await api.get('/kernel/version')
  expect(v.status()).toBe(200)
  expect((await v.json()).version).toMatch(/^v\d/)
  expect((await api.get('/kernel/proxies')).status()).toBe(200)
  expect((await api.get('/kernel/rules')).status()).toBe(200)

  for (const [method, path] of [
    ['PUT', '/kernel/configs'],
    ['POST', '/kernel/upgrade'],
    ['POST', '/kernel/upgrade/ui'],
    ['GET', '/kernel/debug/pprof'],
  ]) {
    const r = await api.fetch(path, { method, data: {} })
    expect(r.status(), `${method} ${path}`).toBe(403)
  }

  const bad = await api.patch('/kernel/configs', { data: { 'allow-lan': true } })
  expect(bad.status()).toBe(403)
  expect((await bad.json()).message).toContain('只能改 mode 和 log-level')

  expect((await api.patch('/kernel/configs', { data: { mode: 'global' } })).status()).toBe(204)
  expect((await (await api.get('/kernel/configs')).json()).mode.toLowerCase()).toBe('global')
})

test('运行时页面占位：打开内置 zashboard 并连上内核', async ({ page, context }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  await login(page)
  await page.goto('/#/settings')
  await expect(page.getByText('「设置」页面尚未接入管理服务')).toBeVisible()
  const [zash] = await Promise.all([context.waitForEvent('page'), page.getByRole('link', { name: '在 zashboard 中查看' }).click()])
  const ok = zash.waitForResponse((r) => r.url().includes('/kernel/proxies') && r.status() === 200, { timeout: 20_000 })
  await ok
  await expect(zash).toHaveURL(/\/ui\//)
})
