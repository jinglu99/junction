import { expect, test } from '@playwright/test'
import { PASSWORD, reset } from './helpers'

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

test('内置 zashboard 已撤掉：/ui/ 及其下的文件都不存在', async ({ request }) => {
  test.skip(test.info().project.name === 'mobile', '接口用例只跑一次')
  for (const path of ['/ui/', '/ui/index.html']) {
    const r = await request.get(path)
    expect(r.status(), path).toBe(404)
  }
})
