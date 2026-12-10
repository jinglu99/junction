import { expect, test, type Page } from '@playwright/test'
import { bar, envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function addGroup(page: Page, name: string, sub: string) {
  await page.goto('/#/groups')
  await page.getByRole('button', { name: '新增分组' }).click()
  const drawer = page.locator('.group-drawer')
  await drawer.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill(name)
  await drawer.locator('.el-form-item').filter({ hasText: '订阅' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: sub }).click()
  await drawer.locator('.el-drawer__header').click()
  await drawer.getByRole('button', { name: '保存' }).click()
}

test('链式代理：落地节点设置前置分组 → 卡片显示链路 → 应用 → 流量先经前置节点；包含本订阅的分组不能选', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  const env = await envInfo(request)
  const port = /port: (\d+)/.exec(await (await request.get(env.subOK)).text())![1]

  await login(page)
  // 前置：远程订阅「测试机场」→ 分组「机场」
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  let dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('测试机场')
  await dlg.getByRole('textbox', { name: '订阅地址' }).fill(env.subOK)
  await dlg.getByRole('button', { name: '测试' }).click()
  await expect(dlg.getByText('解析成功：1 个节点')).toBeVisible()
  await dlg.getByRole('button', { name: '保存' }).click()
  await addGroup(page, '机场', '测试机场')

  // 落地：手动订阅（指向同一个假节点），前置代理选「机场」
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  dlg = page.getByRole('dialog', { name: '添加订阅' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('落地')
  await dlg.getByText('手动填写').click()
  await expect(dlg.getByText('拉取订阅时经过')).toHaveCount(0)
  await dlg.getByRole('textbox', { name: '* 节点', exact: true }).fill(`socks5://127.0.0.1:${port}#落地节点`)
  await dlg.locator('.el-form-item').filter({ hasText: '前置代理' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '机场' }).click()
  await dlg.getByRole('button', { name: '保存' }).click()

  const card = page.locator('.scard').filter({ hasText: '落地' })
  await expect(card).toContainText('前置代理')
  await expect(card).toContainText('机场')
  await expect(card).toContainText('→ 本订阅节点 → 目标')

  await addGroup(page, '落地组', '落地')

  // 含本订阅节点的分组置灰并说明原因
  await page.goto('/#/subscriptions')
  await card.getByRole('button', { name: '编辑' }).click()
  const ed = page.getByRole('dialog', { name: '编辑订阅：落地' })
  await ed.locator('.el-form-item').filter({ hasText: '前置代理' }).locator('.el-select').click()
  const loop = page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '落地组' })
  await expect(loop).toHaveClass(/is-disabled/)
  await expect(loop).toContainText('包含本订阅的节点，会形成循环')
  await ed.locator('.el-dialog__header').click()
  await ed.getByRole('button', { name: '取消' }).click()

  // 兜底走「落地组」，应用
  await page.goto('/#/rules')
  await page.locator('.el-table__body tr').filter({ hasText: 'MATCH' }).getByRole('button', { name: '编辑' }).click()
  const rd = page.getByRole('dialog')
  await rd.locator('.el-form-item').filter({ hasText: '目标' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: '落地组' }).first().click()
  await rd.getByRole('button', { name: '保存' }).click()
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await page.getByRole('button', { name: '关闭', exact: true }).click({ timeout: 30_000 })
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #2', { timeout: 30_000 })

  // 一次请求在假节点上记两跳：前置节点连到落地节点，落地节点再连到目标；不经前置时只有一跳
  const before = (await envInfo(request)).nodeHits
  expect(await probe(request)).toBe(true)
  expect((await envInfo(request)).nodeHits - before).toBeGreaterThanOrEqual(2)
  expect(errors).toEqual([])
})
