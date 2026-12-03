import { expect, test } from '@playwright/test'
import { login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('打开登录页：显示品牌、副标题和密码框，没有控制台错误', async ({ page }) => {
  const errors = watchConsole(page)
  await page.goto('/#/login')
  await expect(page.getByText('Junction', { exact: true })).toBeVisible()
  await expect(page.getByText('代理管理服务 · 仅限局域网访问')).toBeVisible()
  await expect(page.getByPlaceholder('管理密码')).toBeVisible()
  await expect(page.getByRole('button', { name: '登录' })).toBeVisible()
  await expect(page.getByText('演示环境密码')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('未登录访问其他页面会跳转到登录页', async ({ page }) => {
  await page.goto('/#/rules')
  await expect(page).toHaveURL(/#\/login/)
})

test('密码错误提示；登录后进入规则页；退出后回到登录页', async ({ page }) => {
  const errors = watchConsole(page)
  await page.goto('/#/login')
  await page.getByPlaceholder('管理密码').fill('wrong-password')
  await page.getByRole('button', { name: '登录' }).click()
  await expect(page.getByText('密码错误')).toBeVisible()

  await login(page)
  await expect(page.getByText('10.255.0.0/16').first()).toBeVisible()

  await page.locator('.header').getByRole('button').last().click()
  await page.getByText('退出登录').click()
  await expect(page).toHaveURL(/#\/login/)
  await page.goto('/#/rules')
  await expect(page).toHaveURL(/#\/login/)
  expect(errors).toEqual([])
})

test('会话失效（服务重启）后操作会回到登录页', async ({ page, request }) => {
  await login(page)
  await reset(request)
  await page.reload()
  await expect(page).toHaveURL(/#\/login/)
})

test('导出页面已接入管理服务（不再显示未接入占位）', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/exports')
  await expect(page.getByRole('heading', { name: '导出 Clash 配置' })).toBeVisible()
  await expect(page.getByText('还没有导出链接')).toBeVisible()
  expect(errors).toEqual([])
})
