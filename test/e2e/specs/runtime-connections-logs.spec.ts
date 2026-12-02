import { expect, test } from '@playwright/test'
import { envInfo, hold, holding, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('连接页：经内核建立的连接出现在列表里，断开后移到已关闭', async ({ page, request }) => {
  const errors = watchConsole(page)
  const mobile = test.info().project.name === 'mobile'
  await login(page)
  await page.goto('/#/connections')
  await hold(request)
  // 内核自己拉订阅 / 规则集的连接也连着同一台假服务器，但没有来源地址；手机上不显示“来源”一列，按主机匹配
  const row = mobile
    ? page.locator('.el-table__row').filter({ hasText: '127.0.0.1' })
    : page.locator('.el-table__row').filter({ has: page.locator('td:nth-child(3)', { hasText: '127.0.0.1' }) })
  await expect(row).toHaveCount(1, { timeout: 10_000 })
  await expect(row).toContainText('DIRECT')
  await row.locator('.el-button').click()
  await expect(page.getByText('已断开 127.0.0.1')).toBeVisible()
  await expect.poll(() => holding(request), { timeout: 10_000 }).toBe(false)
  await expect(row).toHaveCount(0)
  await page.getByText(/^已关闭/).click()
  await page.locator('.el-table__row').filter({ hasText: '127.0.0.1' }).first().click()
  await expect(page.getByRole('dialog', { name: '连接详情' })).toContainText('DIRECT')
  expect(errors).toEqual([])
})

test('日志页：经内核的请求出现在实时日志里；概览显示内核运行中', async ({ page, request }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/overview')
  await expect(page.getByText('运行中', { exact: true })).toBeVisible()
  await page.goto('/#/logs')
  const fake = (await envInfo(request)).subOK.replace(/^http:\/\//, '').split('/')[0]
  await expect(async () => {
    expect(await probe(request)).toBe(true)
    await expect(page.locator('.logs')).toContainText(`--> ${fake}`, { timeout: 1000 })
  }).toPass({ timeout: 15_000 })
  expect(errors).toEqual([])
})
