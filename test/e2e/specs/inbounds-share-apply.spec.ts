import { expect, test, type Page } from '@playwright/test'
import { bar, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

const card = (page: Page, name: string) => page.locator('[data-test="inbound-card"]').filter({ hasText: name })

test('入站：添加 → 端口冲突提示 → 应用 → 二次确认后显示分享链接和二维码；密钥默认打码；删除要确认', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/inbounds')
  await expect(page.getByText('还没有入站')).toBeVisible()

  await page.locator('input[data-test="inbound-host"]').fill('home.example.com')
  await page.locator('.host').getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('对外地址已保存')).toBeVisible()

  // 端口和代理端口冲突时当场提示、不能保存
  await page.getByRole('button', { name: '添加入站' }).click()
  const dlg = page.getByRole('dialog', { name: '添加入站' })
  await dlg.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('回家')
  const port = dlg.locator('.el-form-item').filter({ hasText: '端口' }).locator('input')
  const mixed = (await (await page.request.get('/api/working')).json()).snapshot.baseSettings.mixedPort
  await port.fill(String(mixed))
  await port.blur()
  await expect(dlg).toContainText(`端口 ${mixed} 已被代理端口占用`)
  await expect(dlg.getByRole('button', { name: '保存' })).toBeDisabled()
  await port.fill('8388')
  await port.blur()
  await dlg.getByText('全部直连').click()
  await dlg.getByRole('button', { name: '保存' }).click()

  const c = card(page, '回家')
  await expect(c).toContainText('新增，待应用')
  await expect(c).toContainText('全部直连')
  await expect(c).toContainText('******')

  // 未应用时分享会提示要先应用
  await c.getByRole('button', { name: '分享' }).click()
  await page.getByRole('dialog', { name: '显示分享链接' }).getByRole('button', { name: '显示' }).click()
  const share = page.getByRole('dialog', { name: '分享入站：回家' })
  await expect(share).toContainText('还没应用')
  await share.locator('.el-dialog__footer').getByRole('button', { name: '关闭' }).click()

  await bar(page).getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(bar(page)).not.toContainText('未应用', { timeout: 15_000 })
  await expect(c).not.toContainText('待应用')

  await c.getByRole('button', { name: '分享' }).click()
  await page.getByRole('dialog', { name: '显示分享链接' }).getByRole('button', { name: '显示' }).click()
  await expect(share).not.toContainText('还没应用')
  await expect(share.locator('[data-test="inbound-link"]')).toHaveText(/^ss:\/\/[A-Za-z0-9_-]+@home\.example\.com:8388#/)
  await expect(share.locator('[data-test="inbound-qr"]')).toBeVisible()
  await share.locator('.el-dialog__footer').getByRole('button', { name: '关闭' }).click()

  // 取消删除什么都不变；确认后删除
  await c.getByRole('button', { name: '删除' }).click()
  await page.getByRole('dialog', { name: '删除入站' }).getByRole('button', { name: '取消' }).click()
  await expect(c).toBeVisible()
  await c.getByRole('button', { name: '删除' }).click()
  await page.getByRole('dialog', { name: '删除入站' }).getByRole('button', { name: '删除' }).click()
  await expect(c).toHaveCount(0)
  await expect(bar(page)).toContainText('1 处修改未应用')
  expect(errors).toEqual([])
})
