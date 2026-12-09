import { expect, test, type Page } from '@playwright/test'
import { bar, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// Element 的下拉选项关闭后仍留在页面里，只在当前展开的下拉里选
const pick = (page: Page, listbox: string, opt: { name: string; exact?: boolean }) =>
  page.getByRole('listbox', { name: listbox }).getByRole('option', opt).click()

test('导出单独分流：经家里只能独立规则 → 预览与拉取只有自己的规则和兜底 → 改回订阅节点时报错定位到第几条 → 切回沿用主规则 → 从主规则复制', async ({ page, request }) => {
  const errors = watchConsole(page)
  await login(page)

  // 入站页：对外地址 + 一个入站并应用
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

  // 新建链接：经家里上网只能用独立规则，两条规则，兜底直连
  await page.goto('/#/exports')
  await page.getByRole('button', { name: '新建导出链接' }).first().click()
  const form = page.getByRole('dialog', { name: '新建导出链接' })
  await form.getByPlaceholder('例如 我的 iPhone').fill('出门手机')
  await form.locator('[data-test="export-via"]').click()
  await pick(page, '上网方式', { name: '经家里的入站：回家' })
  await expect(form).toContainText('经家里时节点和旁路由不同，需要单独配置分流规则')
  await expect(form.locator('[data-test="export-own"]')).toHaveCount(0)

  await form.getByRole('button', { name: '添加规则' }).click()
  const r1 = form.locator('[data-test="export-rule"]').nth(0)
  await r1.getByRole('textbox', { name: '规则值' }).fill(' google.com ')
  await r1.getByRole('textbox', { name: '备注' }).fill('谷歌走家里')

  await form.getByRole('button', { name: '添加规则' }).click()
  const r2 = form.locator('[data-test="export-rule"]').nth(1)
  await r2.locator('.x-type').click()
  await pick(page, '规则类型', { name: 'IP-CIDR', exact: true })
  await r2.getByRole('textbox', { name: '规则值' }).fill('10.0.0.0/8')
  await r2.locator('.x-target').click()
  await pick(page, '规则目标', { name: '直连（DIRECT）' })
  // 把第二条移到最前
  await r2.getByRole('button', { name: '上移' }).click()

  await form.locator('[data-test="export-match"]').click()
  await pick(page, '兜底', { name: '直连（DIRECT）' })
  await form.getByRole('button', { name: '创建' }).click()

  const card = page.locator('.link').filter({ hasText: '出门手机' })
  await expect(card.locator('[data-test="export-rules-tag"]')).toHaveText('独立规则 2 条')
  await expect(card).toContainText('兜底：直连')

  // 预览：只有这两条规则和兜底，不带主规则
  await card.getByRole('button', { name: '预览' }).click()
  const drawer = page.locator('.el-drawer:visible')
  const pv = drawer.locator('.cm-content')
  await expect(pv).toContainText('- IP-CIDR,10.0.0.0/8,DIRECT')
  await expect(pv).toContainText('- DOMAIN-SUFFIX,google.com,家里（回家） # 谷歌走家里')
  await expect(pv).toContainText('- MATCH,DIRECT')
  await drawer.locator('.el-drawer__close-btn').click()

  // 客户端拉取的配置一致
  const list: Array<{ token: string }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  const text = await (await request.get(`/sub/${list[0].token}`)).text()
  const rules = text.slice(text.indexOf('\nrules:\n'))
  expect(rules).toBe('\nrules:\n  - IP-CIDR,10.0.0.0/8,DIRECT\n  - DOMAIN-SUFFIX,google.com,家里（回家） # 谷歌走家里\n  - MATCH,DIRECT\n')
  expect(text).not.toContain('proxy-groups')

  // 改回订阅节点：用到「家里」的规则不能保存，提示第几条
  await card.getByRole('button', { name: '设置' }).click()
  const edit = page.getByRole('dialog', { name: '链接设置' })
  await expect(edit.locator('[data-test="export-rule"]')).toHaveCount(2)
  await edit.locator('[data-test="export-via"]').click()
  await pick(page, '上网方式', { name: '订阅节点（默认）' })
  await edit.getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('第 2 条分流规则的目标是“家里”')).toBeVisible()

  // 删掉这条后保存成功
  await edit.locator('[data-test="export-rule"]').nth(1).getByRole('button', { name: '删除规则' }).click()
  await edit.getByRole('button', { name: '保存' }).click()
  await expect(card.locator('[data-test="export-rules-tag"]')).toHaveText('独立规则 1 条')

  // 订阅节点下切回沿用主规则：剩下的规则变成额外规则，兜底沿用主规则
  await card.getByRole('button', { name: '设置' }).click()
  await edit.locator('[data-test="export-own"]').getByText('沿用主规则').click()
  await edit.locator('[data-test="export-match"]').click()
  await pick(page, '兜底', { name: '沿用主规则' })
  await edit.getByRole('button', { name: '保存' }).click()
  await expect(card.locator('[data-test="export-rules-tag"]')).toHaveText('额外规则 1 条')
  await expect(card).not.toContainText('兜底：')

  // 再新建一个经家里的链接，从主规则复制
  await page.getByRole('button', { name: '新建导出链接' }).first().click()
  await form.getByPlaceholder('例如 我的 iPhone').fill('平板')
  await form.locator('[data-test="export-via"]').click()
  await pick(page, '上网方式', { name: '经家里的入站：回家' })
  await form.getByRole('button', { name: '从主规则复制' }).click()
  await page.getByRole('dialog', { name: '从主规则复制' }).getByRole('button', { name: '替换' }).click()
  await expect(page.getByText(/已复制 \d+ 条规则/)).toBeVisible()
  await form.getByRole('button', { name: '创建' }).click()
  await expect(page.locator('.link').filter({ hasText: '平板' }).locator('[data-test="export-rules-tag"]')).toContainText('独立规则')
  expect(errors.filter((e) => !e.includes('422'))).toEqual([])
})
