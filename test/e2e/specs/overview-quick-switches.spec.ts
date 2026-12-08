import { expect, test } from '@playwright/test'
import { DESKTOP_TOKEN, login, PASSWORD, reset, watchConsole } from './helpers'

test('概览快捷开关：切运行模式立即生效；有未应用的修改时 TUN 开关置灰并说明原因', async ({ page, playwright, baseURL, request }) => {
  await reset(request)
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const mode = async () => ((await (await api.get('/kernel/configs')).json()).mode as string).toLowerCase()

  await page.goto('/#/overview')
  const card = page.getByTestId('quick-switches')
  await expect(card.getByRole('radio', { name: '规则' })).toBeChecked()
  await expect(card.getByText('系统代理')).toHaveCount(0)
  const tun = card.getByRole('switch', { name: 'TUN 模式' })
  await expect(tun).toBeEnabled()

  await card.locator('.el-radio-button').filter({ hasText: /^全局$/ }).click()
  await expect(page.getByText('已切换为全局模式（临时）')).toBeVisible()
  await expect.poll(mode).toBe('global')
  await expect(card).toContainText('内核重启后恢复为规则')

  const w = await (await api.get('/api/working')).json()
  const put = await api.put('/api/base-settings', { data: { ...w.snapshot.baseSettings, logLevel: 'debug' }, headers: { 'If-Match': String(w.version) } })
  expect(put.status()).toBe(200)
  await page.reload()
  await expect(tun).toBeDisabled()
  await tun.locator('..').hover()
  await expect(page.locator('.el-popper:visible')).toContainText('处修改未应用：先应用或放弃，再切换 TUN')
  expect(errors).toEqual([])
})

test('概览快捷开关：docker 部署下 TUN 开关置灰，说明不支持', async ({ page, request }) => {
  await reset(request, { docker: true })
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/overview')
  const tun = page.getByTestId('quick-switches').getByRole('switch', { name: 'TUN 模式' })
  await expect(tun).toBeDisabled()
  await tun.locator('..').hover()
  await expect(page.locator('.el-popper:visible')).toContainText('docker 部署不支持 TUN')
  expect(errors).toEqual([])
})

test('概览快捷开关：桌面版多一个系统代理开关', async ({ page, request }) => {
  await reset(request, { desktop: true })
  await page.goto(`/api/desktop/session?token=${DESKTOP_TOKEN}`)
  await page.goto('/#/overview')
  const card = page.getByTestId('quick-switches')
  await expect(card.getByRole('switch', { name: '系统代理' })).toHaveCount(1)
  await expect(card).toContainText('接管本机所有应用的流量')
})
