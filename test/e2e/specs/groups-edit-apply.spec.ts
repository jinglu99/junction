import { expect, test, type Page } from '@playwright/test'
import { bar, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function newGroup(page: Page, name: string, members: string[]) {
  await page.getByRole('button', { name: '新增分组' }).click()
  const drawer = page.locator('.group-drawer')
  await drawer.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill(name)
  await drawer.locator('.el-form-item').filter({ hasText: '成员' }).locator('.el-select').click()
  for (const m of members) await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: new RegExp(`^${m}$`) }).click()
  await drawer.locator('.el-drawer__header').click()
  await drawer.getByRole('button', { name: '保存' }).click()
  await expect(page.locator('.gcard').filter({ hasText: name })).toBeVisible()
}

test('新增分组 → 规则引用 → 应用成功；被引用的分组不能删除；未引用的可以删除', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/groups')
  await expect(page.getByText('探测出口地区')).toBeVisible()
  await newGroup(page, '代理', ['DIRECT', 'REJECT'])
  await newGroup(page, '临时', ['DIRECT'])
  await expect(bar(page)).toContainText('2 处修改未应用')

  // 规则页把第一条规则的目标改成新分组
  await page.goto('/#/rules')
  await page.locator('.el-table__body tr').nth(0).getByRole('button', { name: '编辑' }).click()
  const dlg = page.getByRole('dialog')
  await dlg.locator('.el-form-item').filter({ hasText: '目标' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '代理' }).first().click()
  await dlg.getByRole('button', { name: '保存' }).click()
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText('已生效 · 版本 #2')).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()

  await page.goto('/#/groups')
  const used = page.locator('.gcard').filter({ hasText: '代理' })
  await expect(used).toContainText('被引用')
  await used.getByRole('button', { name: '删除' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '删除' }).click()
  await expect(page.getByText(/该分组仍被引用：规则/)).toBeVisible()
  await expect(used).toBeVisible()

  const temp = page.locator('.gcard').filter({ hasText: '临时' })
  await temp.getByRole('button', { name: '删除' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '删除' }).click()
  await expect(temp).toHaveCount(0)
  expect(errors).toEqual([])
})

test('拖动调整分组顺序后保存', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  await login(page)
  await page.goto('/#/groups')
  await newGroup(page, '甲', ['DIRECT'])
  await newGroup(page, '乙', ['DIRECT'])
  const cards = page.locator('.gcard')
  await expect(cards.nth(0)).toContainText('甲')
  await cards.nth(1).locator('.drag-handle').dragTo(cards.nth(0), { targetPosition: { x: 20, y: 5 } })
  await expect(page.getByText('顺序已调整')).toBeVisible()
  await page.reload()
  await expect(page.locator('.gcard').nth(0)).toContainText('乙')
})
