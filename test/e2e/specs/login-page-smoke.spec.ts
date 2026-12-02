import { expect, test } from '@playwright/test'

test('打开登录页：显示品牌、副标题和密码框，没有控制台错误', async ({ page }) => {
  const errors: string[] = []
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text())
  })
  page.on('pageerror', (err) => errors.push(err.message))

  await page.goto('/#/login')

  await expect(page.getByText('Junction', { exact: true })).toBeVisible()
  await expect(page.getByText('代理管理服务 · 仅限局域网访问')).toBeVisible()
  await expect(page.getByPlaceholder('管理密码')).toBeVisible()
  await expect(page.getByRole('button', { name: '登录' })).toBeVisible()
  expect(errors).toEqual([])
})

test('未登录访问其他页面会跳转到登录页', async ({ page }) => {
  await page.goto('/#/rules')
  await expect(page).toHaveURL(/#\/login/)
})
