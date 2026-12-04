import { expect, test, type Locator, type Page } from '@playwright/test'
import { envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// 内核在线更新：发布信息和发布文件都由测试环境里的假 GitHub 提供，更新服务（junction kernel-update）和内核重启都是真的。
// 假 GitHub 上：上一个真实版本能正常更新过去；v1.19.1 的文件被篡改过；预发布版 v1.19.99-alpha.1 校验配置必然失败；
// v1.19.99 其实包着真实内核，起来后报的版本号不对，健康检查不过、自动切回。

const UPDATE_TIMEOUT = 60_000

function versionItem(page: Page, tag: string): Locator {
  const mobile = test.info().project.name === 'mobile'
  const body = page.getByTestId(mobile ? 'versions-list' : 'versions-table')
  return body.locator(mobile ? '.vitem' : '.el-table__row').filter({ has: page.locator('.mono', { hasText: new RegExp(`^${tag.replaceAll('.', '\\.')}$`) }) })
}

/** 点版本那一行的按钮，确认后等更新跑完，返回结果框。 */
async function runUpdate(page: Page, tag: string, button: string): Promise<Locator> {
  const action = versionItem(page, tag).getByTestId('version-action')
  await expect(action).toHaveText(button)
  await action.click()
  const box = page.locator('.el-message-box')
  await expect(box).toContainText('所有连接都会断开')
  await box.getByRole('button', { name: button === '切换到此版本' ? '切换' : '更新' }).click()
  const dialog = page.getByTestId('kernel-update-dialog')
  const result = dialog.getByTestId('kernel-update-result')
  await expect(result).toBeVisible({ timeout: UPDATE_TIMEOUT })
  return result
}

async function closeDialog(page: Page) {
  const dialog = page.getByTestId('kernel-update-dialog')
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(dialog).toBeHidden()
}

async function history(page: Page): Promise<Locator> {
  const section = page.getByTestId('kernel-updates')
  if (!(await section.locator('.el-collapse-item__wrap').isVisible())) await section.locator('.el-collapse-item__header').click()
  return section.getByTestId('kernel-update-record')
}

test('更新到另一个真实版本，再切回原来的版本；更新历史记下两次', async ({ page, request }) => {
  test.setTimeout(150_000)
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/settings')
  const summary = page.getByTestId('versions-summary')
  await expect(summary).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）`, { timeout: 15_000 })

  let result = await runUpdate(page, env.previousVersion, '安装并切换')
  await expect(result).toContainText(`已切换到 ${env.previousVersion}，内核运行正常`)
  const steps = page.getByTestId('kernel-update-step')
  await expect(steps).toHaveCount(3)
  await expect(steps.nth(0)).toContainText('下载、校验并安装')
  await expect(steps.nth(2)).toContainText('健康检查')
  await expect(page.getByTestId('kernel-update-dialog').locator('li.failed')).toHaveCount(0)
  await closeDialog(page)
  await expect(summary).toHaveText(`正在运行 ${env.previousVersion} · 已安装 ${env.kernelVersion}、${env.previousVersion}（当前）`)
  expect(await probe(request)).toBe(true)

  // 切回已经装着的版本：不用下载
  result = await runUpdate(page, env.kernelVersion, '切换到此版本')
  await expect(result).toContainText(`已切换到 ${env.kernelVersion}，内核运行正常`)
  await expect(page.getByTestId('kernel-update-step').first()).toContainText(`切换到已安装的 ${env.kernelVersion}`)
  await closeDialog(page)
  await expect(summary).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）、${env.previousVersion}`)

  const records = await history(page)
  await expect(records).toHaveCount(2)
  await expect(records.nth(0)).toContainText(`${env.previousVersion} → ${env.kernelVersion}`)
  await expect(records.nth(0)).toContainText('已更新')
  await expect(records.nth(1)).toContainText(`${env.kernelVersion} → ${env.previousVersion}`)
  expect(errors).toEqual([])
})

test('发布文件的 sha256 对不上：中止，内核不动', async ({ page, request }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/settings')
  const result = await runUpdate(page, 'v1.19.1', '安装并切换')
  await expect(result).toContainText(`下载 v1.19.1 失败，内核没有改动，仍在用 ${env.kernelVersion}`)
  await expect(result).toContainText('sha256 不一致')
  await expect(page.getByTestId('kernel-update-dialog').locator('li.failed')).toHaveCount(1)
  await closeDialog(page)
  await expect(page.getByTestId('versions-summary')).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）`)
  await expect((await history(page)).first()).toContainText('失败')
  expect(await probe(request)).toBe(true)
  expect(errors).toEqual([])
})

test('新版本校验当前配置不通过：中止，不重启内核，错误带回页面', async ({ page, request }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/settings')
  await page.getByTestId('versions-prerelease').click()
  const result = await runUpdate(page, 'v1.19.99-alpha.1', '更新')
  await expect(result).toContainText(`v1.19.99-alpha.1 校验当前配置没有通过，内核没有改动，仍在用 ${env.kernelVersion}`)
  await expect(result).toContainText('这个假内核不认识当前的配置')
  await expect(page.getByTestId('kernel-update-step')).toHaveCount(1)
  await closeDialog(page)
  // 刚装上的版本校验不过时连目录一起删掉
  await expect(page.getByTestId('versions-summary')).toHaveText(`正在运行 ${env.kernelVersion} · 已安装 ${env.kernelVersion}（当前）`)
  expect(await probe(request)).toBe(true)
  expect(errors).toEqual([])
})

test('新版本起来后健康检查不过：自动切回原来的版本，代理照常工作', async ({ page, request }) => {
  test.setTimeout(120_000)
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/settings')
  const result = await runUpdate(page, 'v1.19.99', '更新')
  await expect(result).toContainText(`v1.19.99 启动后不正常，已自动切回 ${env.kernelVersion}`)
  await expect(result).toContainText(`内核报的版本是 ${env.kernelVersion}，不是 v1.19.99`)
  const dialog = page.getByTestId('kernel-update-dialog')
  await expect(dialog.locator('li.failed')).toHaveCount(1)
  await expect(dialog.locator('li.failed')).toContainText('健康检查')
  await expect(dialog.getByTestId('kernel-update-step').filter({ hasText: '切回原来的版本' })).toContainText(`已切回 ${env.kernelVersion}`)
  await closeDialog(page)
  await expect(page.getByTestId('versions-summary')).toContainText(`正在运行 ${env.kernelVersion}`)
  await expect(page.getByTestId('versions-summary')).toContainText(`${env.kernelVersion}（当前）`)
  await expect((await history(page)).first()).toContainText('已自动切回')
  expect(await probe(request)).toBe(true)
  expect(errors).toEqual([])
})
