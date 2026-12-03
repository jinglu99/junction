import { expect, test } from '@playwright/test'
import { login, probe, reset, stopKernel, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('看门狗：内核停止响应后不用刷新页面就出现告警；在告警里重启内核后恢复，告警消失', async ({ page, request }) => {
  const errors = watchConsole(page)
  await login(page)
  const alert = page.getByTestId('kernel-alert')
  await expect(alert).toHaveCount(0)

  // 管理服务每 5 秒探测一次内核，连续两次失败才判定为没有响应；页面再每 5 秒读一次状态
  await stopKernel(request)
  await expect(alert).toBeVisible({ timeout: 25_000 })
  await expect(alert).toContainText('连不上内核')
  await expect(alert).toContainText('已持续')
  await expect(alert).toContainText('在这里重启可以恢复')
  expect(await probe(request)).toBe(false)

  // 重启要过两道确认；第一个对话框淡出期间页面上会同时有两个，取最后打开的那个
  await alert.getByRole('button', { name: '重启内核' }).click()
  const boxes = page.locator('.el-message-box')
  await expect(boxes).toContainText('所有连接都会断开')
  await boxes.getByRole('button', { name: '继续' }).click()
  await expect(boxes.last()).toContainText('请输入「重启」')
  await boxes.last().locator('input').fill('重启')
  await boxes.last().getByRole('button', { name: '重启内核' }).click()
  await expect(page.getByText('内核已重启')).toBeVisible({ timeout: 60_000 })
  await expect(alert).toHaveCount(0, { timeout: 25_000 })
  expect(await probe(request)).toBe(true)

  // 内核不通的时候，页面上的实时通道会不停重连，浏览器为此记下的错误是预期的
  expect(errors.filter((e) => !e.includes('WebSocket connection'))).toEqual([])
})
