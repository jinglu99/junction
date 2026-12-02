import { expect, test, type Page } from '@playwright/test'
import { bar, envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function testUrl(page: Page, url: string) {
  const dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '订阅地址' }).fill(url)
  await dlg.getByRole('button', { name: '测试' }).click()
}

test('订阅预检（404 / 网页 / 正常）→ 分组引用 → 应用 → 节点数一致 → 流量经过订阅节点', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  const dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('测试机场')

  await testUrl(page, env.sub404)
  await expect(dlg.getByText('订阅服务器返回 HTTP 404')).toBeVisible()
  await expect(dlg.getByRole('button', { name: '保存' })).toBeDisabled()
  await testUrl(page, env.subHTML)
  await expect(dlg.getByText(/返回内容是网页/)).toBeVisible()
  await testUrl(page, env.subOK)
  await expect(dlg.getByText('解析成功：1 个节点')).toBeVisible()
  await expect(dlg.getByText('socks5 × 1')).toBeVisible()
  await dlg.getByRole('button', { name: '保存' }).click()

  const card = page.locator('.scard').filter({ hasText: '测试机场' })
  await expect(card).toContainText('新增，待应用')
  await expect(card.locator('.num').first()).toHaveText('1')
  await expect(card).not.toContainText('/sub/ok')

  // 分组引用订阅，预览能看到节点
  await page.goto('/#/groups')
  await page.getByRole('button', { name: '新增分组' }).click()
  const drawer = page.locator('.group-drawer')
  await drawer.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('代理')
  await drawer.locator('.el-form-item').filter({ hasText: '订阅' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '测试机场' }).click()
  await drawer.locator('.el-drawer__header').click()
  await expect(drawer.getByText('测试节点 A')).toBeVisible()
  await drawer.getByRole('button', { name: '保存' }).click()

  // 兜底规则改走「代理」，应用
  await page.goto('/#/rules')
  await page.locator('.el-table__body tr').filter({ hasText: 'MATCH' }).getByRole('button', { name: '编辑' }).click()
  const rd = page.getByRole('dialog')
  await rd.locator('.el-form-item').filter({ hasText: '目标' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '代理' }).first().click()
  await rd.getByRole('button', { name: '保存' }).click()
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText('订阅「测试机场」：1 个节点，与预检一致')).toBeVisible({ timeout: 30_000 })
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #2')

  const before = (await envInfo(request)).nodeHits
  expect(await probe(request)).toBe(true)
  expect((await envInfo(request)).nodeHits).toBeGreaterThan(before)

  // 订阅页显示内核里的状态：节点数、流量
  await page.goto('/#/subscriptions')
  await expect(card).not.toContainText('待应用')
  await expect(card).toContainText('已用 3.0 KB / 10.0 GB')
  await card.getByRole('button', { name: '立即更新' }).click()
  await expect(page.getByText('「测试机场」已更新，1 个节点')).toBeVisible()
  expect(errors).toEqual([])
})

test('编辑订阅：不改地址无需预检；显示真实地址需要确认', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  const dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('甲')
  await testUrl(page, env.subOK)
  await expect(dlg.getByText('解析成功')).toBeVisible()
  await dlg.getByRole('button', { name: '保存' }).click()

  const card = page.locator('.scard').filter({ hasText: '甲' })
  await card.getByRole('button', { name: '编辑' }).click()
  const ed = page.getByRole('dialog', { name: '编辑订阅：甲' })
  await expect(ed.getByText('地址未修改，无需预检')).toBeVisible()
  await ed.getByRole('textbox', { name: '名称' }).fill('乙')
  await ed.getByRole('button', { name: '显示' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '显示' }).click()
  await expect(ed.getByRole('textbox', { name: '订阅地址' })).toHaveValue(env.subOK)
  await ed.getByRole('button', { name: '保存' }).click()
  await expect(page.locator('.scard').filter({ hasText: '乙' })).toBeVisible()
})
