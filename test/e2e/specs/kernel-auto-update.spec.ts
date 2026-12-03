import { expect, test, type Page } from '@playwright/test'
import { envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// 自动检查与更新：管理服务启动时向假 GitHub 检查一次，最新稳定版是 v1.19.99（包着真实内核、报的版本号不对，
// 自动更新过去会因健康检查不过被切回）。空闲时段按本机时间，用例里按当前时间算一个包含 / 不包含此刻的窗口。

const pad = (n: number) => String(n).padStart(2, '0')
function clock(offsetHours: number): string {
  const d = new Date(Date.now() + offsetHours * 3600_000)
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function openMenu(page: Page) {
  if (test.info().project.name === 'mobile') await page.locator('.header .el-button').first().click()
}

async function setWindow(page: Page, start: string, end: string) {
  await page.getByTestId('policy-start').fill(start)
  await page.getByTestId('policy-end').fill(end)
}

test('有新稳定版时「设置」菜单上有提醒；关掉提醒后消失', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await openMenu(page)
  await expect(page.getByTestId('settings-new-version')).toBeVisible({ timeout: 15_000 })
  await page.getByRole('menuitem', { name: '设置' }).click()
  await expect(page.getByTestId('update-check')).toContainText('检查：有新稳定版 v1.19.99')

  await page.getByTestId('policy-notify').click()
  await page.getByTestId('policy-save').click()
  await expect(page.getByText('已保存，会按新的设置检查一次')).toBeVisible()
  await openMenu(page)
  await expect(page.getByTestId('settings-new-version')).toHaveCount(0, { timeout: 10_000 })
  expect(errors).toEqual([])
})

test('自动更新：不在空闲时段时等着；改成包含此刻的时段后自动执行，结果记入历史并标“自动”', async ({ page, request }) => {
  test.setTimeout(120_000)
  // 内核重启的几秒里，运行参数的定时读取会拿到 502，不算页面错误
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/settings')
  await expect(page.getByTestId('update-check')).toContainText('有新稳定版 v1.19.99', { timeout: 15_000 })

  await page.getByTestId('policy-auto').click()
  await setWindow(page, clock(2), clock(3))
  await page.getByTestId('policy-save').click()
  await expect(page.getByTestId('update-waiting')).toContainText('等空闲时段', { timeout: 15_000 })
  await expect(page.getByTestId('update-waiting')).toContainText('再更新到 v1.19.99')

  await setWindow(page, clock(-1), clock(1))
  await page.getByTestId('policy-save').click()
  // 自动更新过去、健康检查不过、自动切回；之后不再自动重试
  await expect(page.getByTestId('update-waiting')).toContainText('自动更新到 v1.19.99 没有成功过，不再自动重试', { timeout: 60_000 })
  const section = page.getByTestId('kernel-updates')
  await section.locator('.el-collapse-item__header').click()
  const record = section.getByTestId('kernel-update-record')
  await expect(record).toHaveCount(1, { timeout: 10_000 })
  await expect(record).toContainText(`${env.kernelVersion} → v1.19.99`)
  await expect(record).toContainText('已自动切回')
  await expect(record).toContainText('自动')
  await expect(page.getByTestId('versions-summary')).toContainText(`正在运行 ${env.kernelVersion}`)
  expect(await probe(request)).toBe(true)
  expect(errors.filter((e) => !e.includes('status of 502'))).toEqual([])
})
