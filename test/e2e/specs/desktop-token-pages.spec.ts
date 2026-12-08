import { expect, test } from '@playwright/test'
import { bar, DESKTOP_TOKEN, reset, watchConsole } from './helpers'

// 桌面版（决策 D53）：App 用 token 换会话打开窗口，不用密码；导出、公网访问、内核在线更新和退出登录都不出现。
test.beforeEach(async ({ request }) => reset(request, { desktop: true }))

test('桌面版：token 换会话进入管理页，隐藏旁路由专属功能', async ({ page }) => {
  const errors = watchConsole(page)
  await page.goto(`/api/desktop/session?token=${DESKTOP_TOKEN}`)
  await expect(page).toHaveURL(/\/#\/rules$/)
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #1')

  if (test.info().project.name === 'mobile') await page.locator('.header button').first().click()
  const menu = page.locator('.menu')
  await expect(menu.getByText('历史')).toBeVisible()
  await expect(menu.getByText('导出')).toHaveCount(0)

  await page.goto('/#/exports')
  await expect(page).toHaveURL(/#\/rules$/)

  await page.goto('/#/settings')
  await expect(page.getByTestId('desktop-kernel')).toContainText('桌面版随 App 更新内核')
  await expect(page.getByTestId('versions-table')).toHaveCount(0)
  await expect(page.getByText('退出登录')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('桌面版：token 不对不能换会话，登录页提示从菜单栏打开', async ({ page, request }) => {
  const r = await request.get('/api/desktop/session?token=wrong')
  expect(r.status()).toBe(401)
  expect((await r.json()).message).toContain('从菜单栏')

  // 打开过桌面版的窗口会话失效后回到登录页：不显示密码框，而是说明怎么重新打开
  await page.goto(`/api/desktop/session?token=${DESKTOP_TOKEN}`)
  await expect(page).toHaveURL(/#\/rules$/)
  await page.context().clearCookies()
  await page.reload()
  await expect(page).toHaveURL(/#\/login/)
  await expect(page.getByText('桌面版不用密码')).toBeVisible()
  await expect(page.getByPlaceholder('管理密码')).toHaveCount(0)
})
