import { expect, test } from '@playwright/test'
import { bar, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('历史：查看差异 → 回滚到旧版本 → 生成新版本，草稿回到旧值，内核生效', async ({ page, playwright, baseURL }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const w = await (await api.get('/api/working')).json()
  const r = await api.put('/api/base-settings', { data: { ...w.snapshot.baseSettings, logLevel: 'debug' }, headers: { 'If-Match': String(w.version) } })
  expect(r.status(), await r.text()).toBe(200)
  expect(await (await api.post('/api/apply', { data: { message: '日志改成 debug' } })).text()).toContain('"ok":true')

  await page.goto('/#/history')
  await page.reload()
  await expect(bar(page)).toContainText('运行版本 #2')
  await expect(page.locator('.rev')).toHaveCount(2)
  await expect(page.locator('.dtitle')).toContainText('#2 · 日志改成 debug')
  await page.getByRole('tab', { name: 'YAML 差异' }).click()
  await expect(page.locator('.dl.add')).toContainText('log-level: debug')

  await page.locator('.rev').filter({ hasText: '#1' }).click()
  await expect(page.locator('.dtitle')).toContainText('#1')
  await page.getByRole('button', { name: '回滚到此版本' }).click()
  await page.getByRole('dialog', { name: '回滚' }).getByRole('button', { name: '回滚' }).click()
  await expect(page.getByText('已生效 · 版本 #3')).toBeVisible({ timeout: 30_000 })
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(page.locator('.rev').first()).toContainText('回滚到 #1')

  const after = await (await api.get('/api/working')).json()
  expect(after.snapshot.baseSettings.logLevel).toBe(w.snapshot.baseSettings.logLevel)
  expect((await (await api.get('/kernel/configs')).json())['log-level']).toBe(w.snapshot.baseSettings.logLevel)
  expect(errors).toEqual([])
})
