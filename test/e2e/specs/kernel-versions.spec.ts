import { expect, test, type Locator, type Page } from '@playwright/test'
import { envInfo, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// 发布信息由测试环境里的假 GitHub 提供（RELEASE_API_BASE 指向它），不访问真的 GitHub：
// 比真实内核新的 v1.19.99、一个预发布版、真实的上一个版本、发布文件被篡改的 v1.19.1、没有本平台文件的 v1.19.0；
// 已安装的是真实内核那一个版本。
test('内核版本：显示正在运行和已安装的版本、可用版本和更新提示；可以含预发布版、重新检查', async ({ page, request }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  const mobile = test.info().project.name === 'mobile'
  await login(page)
  await page.goto('/#/settings')
  const summary = page.getByTestId('versions-summary')
  await expect(summary).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）`, { timeout: 15_000 })

  // 电脑上是表格，手机上是一行一个版本的列表
  const body = page.getByTestId(mobile ? 'versions-list' : 'versions-table')
  const item = (tag: string): Locator => body.locator(mobile ? '.vitem' : '.el-table__row').filter({ has: page.locator('.mono', { hasText: new RegExp(`^${tag.replaceAll('.', '\\.')}$`) }) })

  // 有新版本时在列表上方提示
  await expect(page.getByText(`有新版本 v1.19.99`)).toBeVisible()
  await expect(body.locator(mobile ? '.vitem' : '.el-table__row')).toHaveCount(5)
  await expect(item(env.kernelVersion)).toContainText('当前')
  await expect(item('v1.19.99')).toContainText('更新')
  await expect(item('v1.19.1')).toContainText('稳定版')
  // 没有本平台文件的版本说明了原因
  await expect(item('v1.19.0')).toContainText('官方没有发布这个平台的文件')

  // 展开一行看发布说明（Markdown 已整理成纯文本）
  if (mobile) await item('v1.19.99').click()
  else await item('v1.19.99').locator('.el-table__expand-icon').click()
  await expect(body.locator('.notes')).toContainText('假的新版本')
  await expect(body.locator('.notes')).toContainText('• 修复了一些问题')
  await expect(body.locator('.notes')).not.toContainText('##')

  // 默认不含预发布版；勾上后出现
  await expect(body).not.toContainText('v1.19.99-alpha.1')
  await page.getByTestId('versions-prerelease').click()
  await expect(body).toContainText('v1.19.99-alpha.1')
  await expect(body).toContainText('预发布版，可能不稳定')

  // 接口取不到发布信息时：已安装的照常显示，并说明原因
  await page.route('**/api/kernel/versions?*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ kernel: 'mihomo', running: env.kernelVersion, current: env.kernelVersion, installed: [{ version: env.kernelVersion, current: true, size: 1, modTime: '' }], available: [], error: '取不到可用版本：连不上 GitHub' }),
    }),
  )
  await page.getByTestId('versions-refresh').click()
  await expect(page.getByText('取不到可用版本：连不上 GitHub')).toBeVisible()
  await expect(summary).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）`)
  expect(errors.filter((e) => !e.includes('status of 422'))).toEqual([])
})

test('手机布局：内核版本列表不横向滚动，发布说明点一下展开', async ({ page }) => {
  test.skip(test.info().project.name !== 'mobile', '只看手机')
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/settings')
  const list = page.getByTestId('versions-list')
  await expect(list).toBeVisible({ timeout: 15_000 })
  const fits = async (locator: Locator) => {
    const box = await locator.boundingBox()
    const viewport = page.viewportSize()!
    return !!box && box.x >= 0 && box.x + box.width <= viewport.width + 0.5
  }
  await list.scrollIntoViewIfNeeded()
  for (const row of await list.locator('.vitem').all()) {
    expect(await fits(row)).toBe(true)
    expect(await row.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  }
  await expect(list.locator('.notes')).toHaveCount(0)
  const first = list.locator('.vitem').first()
  await first.click()
  await expect(first.locator('.notes')).toBeVisible()
  await first.click()
  await expect(list.locator('.notes')).toHaveCount(0)
  expect(errors).toEqual([])
})
