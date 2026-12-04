import { expect, test, type Page } from '@playwright/test'
import { bar, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function fillRule(page: Page, type: string, value: string, target: string) {
  const dlg = page.getByRole('dialog')
  await dlg.locator('.el-form-item').filter({ hasText: '类型' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: new RegExp(`^${type}`) }).first().click()
  await dlg.locator('.el-form-item').filter({ hasText: /^值/ }).locator('input').fill(value)
  await dlg.locator('.el-form-item').filter({ hasText: '目标' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: target }).first().click()
}

async function applyAll(page: Page) {
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
}

test('新增规则 → 应用失败并定位到出错行 → 修正后应用成功 → 流量命中新规则', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局的表格流程')
  const errors = watchConsole(page)
  await login(page)
  expect(await probe(request)).toBe(true)

  await page.getByRole('button', { name: '新增规则' }).click()
  await fillRule(page, 'IP-CIDR', '999.1.1.1/8', 'REJECT')
  await page.getByRole('dialog').getByRole('button', { name: '保存' }).click()
  await expect(bar(page)).toContainText('1 处修改未应用')

  await applyAll(page)
  await expect(page.getByText('校验失败，配置未生效，草稿已保留')).toBeVisible()
  const row = page.locator('.el-table__body tr.row-error')
  await expect(row).toHaveCount(1)
  await expect(row).toContainText('999.1.1.1/8')
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(bar(page)).toContainText('上次应用失败')
  expect(await probe(request)).toBe(true)

  await row.getByRole('button', { name: '编辑' }).click()
  await page.getByRole('dialog').locator('.el-form-item').filter({ hasText: /^值/ }).locator('input').fill('127.0.0.1/32')
  await page.getByRole('dialog').getByRole('button', { name: '保存' }).click()
  await applyAll(page)
  await expect(page.getByText('已生效 · 版本 #2')).toBeVisible()
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #2')
  await expect(page.locator('.el-table__body tr.row-error')).toHaveCount(0)

  await expect.poll(() => probe(request)).toBe(false)
  expect(errors).toEqual([])
})

test('批量停用、查看差异、丢弃修改', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局的表格流程')
  await login(page)
  const rows = page.locator('.el-table__body tr')
  await rows.nth(0).locator('.el-checkbox').click()
  await page.getByRole('button', { name: '停用', exact: true }).click()
  await expect(rows.nth(0)).toHaveClass(/row-disabled/)
  await expect(bar(page)).toContainText('1 处修改未应用')

  await page.getByRole('button', { name: '查看差异' }).click()
  const diff = page.getByRole('dialog', { name: '未应用的修改' })
  await expect(diff).toContainText('10.255.0.0/16')
  await diff.getByRole('button', { name: '关闭', exact: true }).click()

  await page.locator('.bar').getByRole('button', { name: '丢弃' }).click()
  await page.locator('.el-popconfirm').getByRole('button', { name: '丢弃' }).click()
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #1')
  await expect(rows.nth(0)).not.toHaveClass(/row-disabled/)
})

test('拖动排序后保存为新顺序', async ({ page }) => {
  test.skip(test.info().project.name === 'mobile', '手机上不支持拖动排序')
  await login(page)
  await page.getByRole('button', { name: '新增规则' }).click()
  await fillRule(page, 'DOMAIN-SUFFIX', 'example.com', 'DIRECT')
  await page.getByRole('dialog').getByRole('button', { name: '保存' }).click()
  const rows = page.locator('.el-table__body tr')
  await expect(rows).toHaveCount(3)
  await expect(rows.nth(1)).toContainText('example.com')

  await rows.nth(1).locator('.drag-handle').dragTo(rows.nth(0), { targetPosition: { x: 60, y: 2 } })
  await expect(page.getByText('顺序已调整')).toBeVisible()
  await expect(rows.nth(0)).toContainText('example.com')
  await page.reload()
  await expect(page.locator('.el-table__body tr').nth(0)).toContainText('example.com')
})

test('两个标签页基于同一版本先后保存，后者提示冲突并刷新', async ({ page, context }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局的表格流程')
  await login(page)
  const other = await context.newPage()
  await other.goto('/#/rules')
  await expect(bar(other)).toContainText('配置与内核一致 · 运行版本 #1')

  await page.locator('.el-table__body tr').nth(0).locator('.el-switch').click()
  await expect(bar(page)).toContainText('1 处修改未应用')

  await other.locator('.el-table__body tr').nth(0).getByRole('button', { name: '删除' }).click()
  await other.getByRole('button', { name: '确定' }).click()
  await expect(other.getByText('配置已在其他页面被修改，请刷新后再保存')).toBeVisible()
  await expect(bar(other)).toContainText('1 处修改未应用')
  await expect(other.locator('.el-table__body tr')).toHaveCount(2)
})

test('手机布局：规则以卡片列表显示，可以切换启用', async ({ page }) => {
  test.skip(test.info().project.name !== 'mobile', '只测手机布局')
  const errors = watchConsole(page)
  await login(page)
  const items = page.locator('.m-item')
  await expect(items).toHaveCount(2)
  await expect(items.nth(0)).toContainText('10.255.0.0/16')
  await items.nth(0).locator('.el-switch').click()
  await expect(bar(page)).toContainText('1 处修改未应用')
  await expect(items.nth(0)).toHaveClass(/row-disabled/)
  expect(errors).toEqual([])
})
