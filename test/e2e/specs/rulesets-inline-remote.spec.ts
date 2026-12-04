import { expect, test, type Page } from '@playwright/test'
import { bar, envInfo, login, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function pickTarget(page: Page, scope: ReturnType<Page['getByRole']>, label: string) {
  await scope.locator('.also .el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: new RegExp(`^${label}`) }).first().click()
}

async function applyAll(page: Page, revision: number) {
  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText(`已生效 · 版本 #${revision}`)).toBeVisible({ timeout: 30_000 })
  await page.getByRole('button', { name: '关闭', exact: true }).click()
}

test('手动规则集：写错一行被定位、不能保存 → 修正 → 同时添加规则 → 应用 → 流量命中', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const errors = watchConsole(page)
  await login(page)
  expect(await probe(request)).toBe(true)
  await page.goto('/#/rulesets')
  await page.getByRole('button', { name: '新建手动规则集' }).click()
  const dlg = page.getByRole('dialog', { name: '新建手动规则集' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('本机')
  await dlg.getByText('ipcidr', { exact: true }).click()
  await dlg.locator('textarea').fill('# 本机网段\n300.1.1.1\n127.0.0.0/8')
  await expect(dlg.getByText('第 2 行：')).toBeVisible()
  await expect(dlg.getByRole('button', { name: '保存' })).toBeDisabled()
  await dlg.locator('textarea').fill('# 本机网段\n127.0.0.1\n127.0.0.0/8')
  await expect(dlg.getByText('有效条目 2 条')).toBeVisible()
  await pickTarget(page, dlg, 'REJECT')
  await dlg.getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('已同时添加规则')).toBeVisible()
  const row = page.locator('.el-table__body tr').filter({ hasText: '本机' })
  await expect(row).toContainText('2')
  await expect(bar(page)).toContainText('2 处修改未应用')

  await applyAll(page, 2)
  await expect.poll(() => probe(request)).toBe(false)
  expect(errors).toEqual([])
})

// 规则目标用直连：内核拉取规则集本身也按规则分流，指向拒绝会把拉取自己的请求拒掉（流量命中由手动规则集用例覆盖）
test('远程规则集：内核拉取 → 显示条目数 → 立即更新；改名同步规则引用', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/rulesets')
  await page.getByRole('button', { name: '添加远程规则集' }).click()
  const dlg = page.getByRole('dialog', { name: '添加远程规则集' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('local')
  await dlg.getByText('ipcidr', { exact: true }).click()
  // 只填 mihomo 地址，关掉 sing-box
  await dlg.locator('.src-box').filter({ hasText: 'sing-box' }).locator('.el-switch').click()
  await dlg.locator('.src-box').filter({ hasText: 'mihomo' }).getByRole('textbox').fill(env.ruleSetURL)
  await dlg.locator('.src-box').filter({ hasText: 'mihomo' }).getByText('text', { exact: true }).click()
  await pickTarget(page, dlg, 'DIRECT')
  await dlg.getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('已同时添加规则')).toBeVisible()
  await applyAll(page, 2)

  const row = page.locator('.el-table__body tr').filter({ hasText: 'local' })
  await expect(row).toContainText('1')
  await row.getByRole('button', { name: '更新', exact: true }).click()
  const msg = page.locator('.el-message').filter({ hasText: '「local」' })
  await expect(msg).toBeVisible({ timeout: 20_000 })
  await expect(msg).toHaveText('「local」已更新，1 条')

  // 改名：规则里的引用跟着变
  await row.getByRole('button', { name: '编辑' }).click()
  const ed = page.getByRole('dialog', { name: '编辑规则集：local' })
  await expect(ed.getByText('改名会同时更新引用它的')).toHaveCount(0)
  await ed.getByRole('textbox', { name: '名称' }).fill('local2')
  await expect(ed.getByText('改名会同时更新引用它的 1 条规则')).toBeVisible()
  await ed.getByRole('button', { name: '保存' }).click()
  await page.goto('/#/rules')
  await expect(page.locator('.el-table__body tr').filter({ hasText: 'RULE-SET' })).toContainText('local2')
})

test('远程规则集下载不到：应用在下载这一步失败并定位到规则集，运行中的配置不变', async ({ page, request }) => {
  test.skip(test.info().project.name === 'mobile', '桌面布局')
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/rulesets')
  await page.getByRole('button', { name: '添加远程规则集' }).click()
  const dlg = page.getByRole('dialog', { name: '添加远程规则集' })
  await dlg.getByRole('textbox', { name: '名称' }).fill('missing')
  await dlg.getByText('ipcidr', { exact: true }).click()
  await dlg.locator('.src-box').filter({ hasText: 'sing-box' }).locator('.el-switch').click()
  await dlg.locator('.src-box').filter({ hasText: 'mihomo' }).getByRole('textbox').fill(env.sub404)
  await dlg.locator('.src-box').filter({ hasText: 'mihomo' }).getByText('text', { exact: true }).click()
  await dlg.getByRole('button', { name: '保存' }).click()
  await expect(bar(page)).toContainText('处修改未应用')

  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(page.getByText('下载失败，配置未生效，草稿已保留')).toBeVisible({ timeout: 30_000 })
  await expect(page.locator('.errors').getByText(/规则集「missing」下载失败：规则集服务器返回 HTTP 404；直连不通时请在规则集里设置「经分组拉取」/)).toBeVisible()
  await page.getByRole('button', { name: '去修改' }).click()
  await expect(page).toHaveURL(/#\/rulesets/)
  await expect(bar(page)).toContainText('上次应用失败：规则集「missing」下载失败')
  expect(await probe(request)).toBe(true)
})
