import { expect, test } from '@playwright/test'
import { bar, login, PASSWORD, reset, watchConsole } from './helpers'

// docker 部署不支持 TUN（决策 D43）：开关置灰并说明原因；经接口开启后应用被拒绝，运行中的配置不受影响。
test.beforeEach(async ({ request }) => reset(request, { docker: true }))

test('docker 部署：TUN 开关置灰并说明原因', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/advanced')
  await expect(page.locator('[data-test="tun-unsupported"]')).toContainText('docker 部署不支持 TUN')
  await expect(page.locator('[data-test="tun-enable"] .el-switch')).toHaveClass(/is-disabled/)
  expect(errors).toEqual([])
})

test('docker 部署：经接口开启 TUN 后应用被拒绝，说明处理办法，草稿保留', async ({ page, playwright, baseURL }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const w = await (await api.get('/api/working')).json()
  const put = await api.put('/api/base-settings', {
    data: { ...w.snapshot.baseSettings, tun: { ...w.snapshot.baseSettings.tun, enable: true } },
    headers: { 'If-Match': String(w.version) },
  })
  expect(put.status(), await put.text()).toBe(200)

  await page.reload()
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText('校验失败，配置未生效，草稿已保留')).toBeVisible({ timeout: 30_000 })
  await expect(page.getByRole('dialog').getByText('docker 部署不支持 TUN')).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(bar(page)).toContainText('上次应用失败：docker 部署不支持 TUN')
  expect((await (await api.get('/api/state')).json()).appliedRevisionId).toBe(1)

  // 开着 TUN 时开关可以关掉
  await page.goto('/#/advanced')
  await expect(page.locator('[data-test="tun-enable"] .el-switch')).not.toHaveClass(/is-disabled/)
})
