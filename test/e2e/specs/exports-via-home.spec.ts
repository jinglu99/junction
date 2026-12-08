import { expect, test } from '@playwright/test'
import { bar, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('导出经家里上网：选入站 → 预览只有打码的家里节点 → 拉取得到完整节点、不含订阅 → 被导出使用的入站不能删除', async ({ page, request }) => {
  const errors = watchConsole(page)
  await login(page)

  // 入站页：填对外地址、加一个入站并应用
  await page.goto('/#/inbounds')
  await page.locator('input[data-test="inbound-host"]').fill('home.example.com')
  await page.locator('.host').getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('对外地址已保存')).toBeVisible()
  await page.getByRole('button', { name: '添加入站' }).click()
  const dlg = page.getByRole('dialog', { name: '添加入站' })
  await dlg.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('回家')
  await dlg.locator('.el-form-item').filter({ hasText: '端口' }).locator('input').fill('8388')
  await dlg.getByRole('button', { name: '保存' }).click()
  await bar(page).getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(bar(page)).not.toContainText('未应用', { timeout: 15_000 })
  const closeApply = page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '关闭', exact: true })
  if (await closeApply.isVisible()) await closeApply.click()

  // 导出页：新建链接时选「经家里的入站」
  await page.goto('/#/exports')
  await page.getByRole('button', { name: '新建导出链接' }).first().click()
  const createDlg = page.getByRole('dialog', { name: '新建导出链接' })
  await createDlg.getByPlaceholder('例如 我的 iPhone').fill('出门手机')
  await createDlg.locator('[data-test="export-via"]').click()
  await page.getByRole('option', { name: '经家里的入站：回家' }).click()
  await expect(createDlg).toContainText('客户端只带一个「家里」节点')
  await expect(createDlg.locator('[data-test="export-with-nodes"]')).toBeVisible()
  await createDlg.getByRole('button', { name: '创建' }).click()

  const card = page.locator('.link').filter({ hasText: '出门手机' })
  await expect(card.locator('[data-test="export-via-tag"]')).toHaveText('经家里：回家')

  // 预览：只有家里节点，地址和密钥打码，没有订阅
  await card.getByRole('button', { name: '预览' }).click()
  const drawer = page.locator('.el-drawer:visible')
  const pv = drawer.locator('.cm-content')
  await expect(pv).toContainText('name: 家里（回家）')
  await expect(pv).toContainText("server: '******'")
  await expect(pv).not.toContainText('home.example.com')
  await expect(pv).not.toContainText('proxy-providers')
  await drawer.locator('.el-drawer__close-btn').click()

  // 客户端拉取：完整的家里节点
  const list: Array<{ token: string }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  const text = await (await request.get(`/sub/${list[0].token}`)).text()
  expect(text).toContain('server: home.example.com')
  expect(text).toContain('port: 8388')
  expect(text).toContain('type: ss')
  expect(text).not.toContain('proxy-providers')

  // 设置里打开「同时带上订阅节点」：标签和接口都带上这一项
  await card.getByRole('button', { name: '设置' }).click()
  const edit = page.getByRole('dialog', { name: '链接设置' })
  await expect(edit).toContainText('不导出分组，规则只能选家里、直连或拒绝')
  await edit.locator('[data-test="export-with-nodes"]').click()
  await expect(edit).toContainText('手动选择的分组里「家里」排最前')
  await edit.getByRole('button', { name: '保存' }).click()
  await expect(card.locator('[data-test="export-via-tag"]')).toHaveText('经家里：回家 + 订阅节点')
  const after: Array<{ withNodes: boolean }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  expect(after[0].withNodes).toBe(true)

  // 入站被导出链接使用时不能删除，提示去导出页改选
  await page.goto('/#/inbounds')
  const c = page.locator('[data-test="inbound-card"]').filter({ hasText: '回家' })
  await c.getByRole('button', { name: '删除' }).click()
  await page.getByRole('dialog', { name: '删除入站' }).getByRole('button', { name: '删除' }).click()
  await expect(page.getByText('导出链接「出门手机」经这个入站上网')).toBeVisible()
  await expect(c).toBeVisible()
  expect(errors.filter((e) => !e.includes('422'))).toEqual([])
})
