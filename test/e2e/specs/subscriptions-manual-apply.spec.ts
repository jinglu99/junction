import { expect, test } from '@playwright/test'
import { bar, envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('手动订阅：粘贴 socks5 分享链接 → 测试 → 保存 → 分组引用 → 应用 → 流量经过节点；节点打码与显示', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  const env = await envInfo(request)
  // 假订阅里的 socks5 节点端口，改写成分享链接
  const port = /port: (\d+)/.exec(await (await request.get(env.subOK)).text())![1]
  const link = `socks5://127.0.0.1:${port}#手动节点`

  await login(page)
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  const dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('自建')
  await dlg.getByText('手动填写').click()
  await expect(dlg.getByRole('textbox', { name: '订阅地址' })).toHaveCount(0)
  await expect(dlg.getByText('更新间隔')).toHaveCount(0)

  const content = dlg.getByRole('textbox', { name: '* 节点', exact: true })
  await content.fill('不是节点')
  await dlg.getByRole('button', { name: '测试' }).click()
  await expect(dlg.getByText(/无法解析/)).toBeVisible()
  await content.fill(link)
  await dlg.getByRole('button', { name: '测试' }).click()
  await expect(dlg.getByText('解析成功：1 个节点')).toBeVisible()
  await expect(dlg.getByText('socks5 × 1')).toBeVisible()
  await dlg.getByRole('button', { name: '保存' }).click()

  const card = page.locator('.scard').filter({ hasText: '自建' })
  await expect(card).toContainText('新增，待应用')
  await expect(card).toContainText('手动填写的节点')
  await expect(card.locator('.num').first()).toHaveText('1')
  await expect(card.getByRole('button', { name: '立即更新' })).toBeDisabled()

  await page.goto('/#/groups')
  await page.getByRole('button', { name: '新增分组' }).click()
  const drawer = page.locator('.group-drawer')
  await drawer.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('代理')
  await drawer.locator('.el-form-item').filter({ hasText: '订阅' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '自建' }).click()
  await drawer.locator('.el-drawer__header').click()
  await expect(drawer.getByText('手动节点')).toBeVisible()
  await drawer.getByRole('button', { name: '保存' }).click()

  await page.goto('/#/rules')
  await page.locator('.el-table__body tr').filter({ hasText: 'MATCH' }).getByRole('button', { name: '编辑' }).click()
  const rd = page.getByRole('dialog')
  await rd.locator('.el-form-item').filter({ hasText: '目标' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '代理' }).first().click()
  await rd.getByRole('button', { name: '保存' }).click()
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #2', { timeout: 30_000 })

  const before = (await envInfo(request)).nodeHits
  expect(await probe(request)).toBe(true)
  expect((await envInfo(request)).nodeHits).toBeGreaterThan(before)

  // 页面和预览里没有节点内容；“显示”确认后才回填
  await page.goto('/#/subscriptions')
  await expect(card).not.toContainText('待应用')
  await expect(page.locator('body')).not.toContainText(`127.0.0.1:${port}`)
  await card.getByRole('button', { name: '编辑' }).click()
  const ed = page.getByRole('dialog', { name: '编辑订阅：自建' })
  await expect(ed.getByRole('textbox', { name: '* 节点', exact: true })).toHaveValue('')
  await ed.getByRole('button', { name: '显示' }).click()
  await page.locator('.el-message-box').getByRole('button', { name: '显示' }).click()
  await expect(ed.getByRole('textbox', { name: '* 节点', exact: true })).toHaveValue(link)
  await ed.getByRole('button', { name: '取消' }).click()
  expect(errors).toEqual([])
})
