import { expect, test, type Page } from '@playwright/test'
import { bar, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function applyAll(page: Page, revision: number) {
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText(`已生效 · 版本 #${revision}`)).toBeVisible({ timeout: 30_000 })
  await page.getByRole('button', { name: '关闭', exact: true }).click()
}

const card = (page: Page, title: string) => page.locator('.card').filter({ has: page.locator('.card-title', { hasText: title }) })

test('通用设置：改日志级别 → 保存 → 应用 → 内核生效；预览随草稿更新', async ({ page, playwright, baseURL }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/advanced')
  const settings = card(page, '通用设置')
  await settings.locator('.el-form-item').filter({ hasText: '日志级别' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: /^debug$/ }).click()
  await expect(settings.getByText('已修改，未保存')).toBeVisible()
  await expect(page.locator('.preview-card')).toContainText('log-level: debug')
  await settings.getByRole('button', { name: '保存' }).click()
  await expect(bar(page)).toContainText('1 处修改未应用')
  await applyAll(page, 2)

  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  expect((await (await api.get('/kernel/configs')).json())['log-level']).toBe('debug')
  expect(errors).toEqual([])
})

test('原始覆盖：写由管理服务生成的部分被拦下；合法覆盖保存后出现在预览里', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  await login(page)
  await page.goto('/#/advanced')
  const rawCard = card(page, '原始覆盖')
  const editor = rawCard.locator('.cm-content')
  await editor.click()
  await editor.fill('rules:\n  - MATCH,DIRECT')
  await expect(rawCard.getByText('mihomo 原始覆盖：不能写「rules」')).toBeVisible()
  await expect(rawCard.getByRole('button', { name: '保存' })).toBeDisabled()

  await editor.fill('tcp-concurrent: true')
  await expect(rawCard.locator('.errs')).toHaveCount(0)
  await expect(page.locator('.preview-card')).toContainText('tcp-concurrent: true')
  await rawCard.getByRole('button', { name: '保存' }).click()
  await expect(bar(page)).toContainText('1 处修改未应用')
  await applyAll(page, 2)
})

test('DNS 设置非法时不能保存并说明原因', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  await login(page)
  await page.goto('/#/advanced')
  const settings = card(page, '通用设置')
  const listen = settings.locator('.el-form-item').filter({ hasText: '监听' }).first().locator('input')
  await listen.fill('localhost:53')
  await expect(settings.getByText(/DNS 监听地址「localhost:53」应为 IP:端口/)).toBeVisible()
  await expect(settings.getByRole('button', { name: '保存' })).toBeDisabled()
})
