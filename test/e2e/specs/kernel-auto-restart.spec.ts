import { expect, test } from '@playwright/test'
import { freezeKernel, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// 无响应时自动重启（决策 D42）：暂停内核进程模拟“进程在运行但不响应”，监管者（测试环境的 e2e-env）报 active。
test('开启自动重启后，内核进程在但不响应 → 页面告警 → 到时自动重启并恢复，设置页记下最近一次', async ({ page, request }) => {
  test.setTimeout(120_000)
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/settings')
  const card = page.getByTestId('auto-restart')
  await expect(card.getByTestId('auto-restart-last')).toContainText('最近一次自动重启：没有')

  await card.getByTestId('auto-restart-enabled').click()
  await card.getByTestId('auto-restart-after').locator('input').fill('15')
  await card.getByTestId('auto-restart-save').click()
  await expect(page.getByText('已开启：内核无响应 15 秒后自动重启')).toBeVisible()

  await freezeKernel(request)
  const alert = page.getByTestId('kernel-alert')
  await expect(alert).toBeVisible({ timeout: 25_000 })
  await expect(alert).toContainText('内核没有响应')
  await expect(alert).toContainText('内核进程在运行')

  // 判定为没有响应后 15 秒内自动重启；重启要停掉再启动内核
  await expect(alert).toHaveCount(0, { timeout: 60_000 })
  expect(await probe(request)).toBe(true)
  await expect(card.getByTestId('auto-restart-last')).toContainText('后自动重启', { timeout: 10_000 })
  await expect(card.getByTestId('auto-restart-last')).not.toContainText('失败')

  // 内核不通的那段时间，实时通道重连、运行参数读取失败的记录是预期的
  expect(errors.filter((e) => !e.includes('WebSocket connection') && !e.includes('status of 502'))).toEqual([])
})

test('自动重启默认关着：内核不响应时只告警，不重启', async ({ page, request }) => {
  test.skip(test.info().project.name !== 'desktop', '与布局无关，只在电脑上跑')
  test.setTimeout(90_000)
  await login(page)
  await freezeKernel(request)
  const alert = page.getByTestId('kernel-alert')
  await expect(alert).toContainText('内核没有响应', { timeout: 25_000 })
  // 默认等 60 秒才重启；关着时过了 30 秒仍在告警，内核也没有被重启
  await page.waitForTimeout(30_000)
  await expect(alert).toBeVisible()
  expect(await probe(request)).toBe(false)
})
