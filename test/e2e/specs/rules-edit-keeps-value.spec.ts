import { expect, test, type APIRequestContext } from '@playwright/test'
import { envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

test('编辑规则：先后打开不同类型的规则，值不会被清空；在对话框里改类型才清空', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const rs = await api.post('/api/rulesets', {
    data: { name: 'local', behavior: 'ipcidr', kind: 'remote', interval: 86400, sources: { mihomo: { url: env.ruleSetURL, format: 'text' } } },
    headers: { 'If-Match': String(await version(api)) },
  })
  expect(rs.status(), await rs.text()).toBe(200)
  const wk = await (await api.get('/api/working')).json()
  const rules = [{ id: 'r-set', order: 0, type: 'RULE-SET', value: 'local', target: 'DIRECT', noResolve: false, enabled: true, note: '' }, ...wk.snapshot.rules]
  const put = await api.put('/api/rules', { data: rules, headers: { 'If-Match': String(wk.version) } })
  expect(put.status(), await put.text()).toBe(200)
  await api.dispose()

  await page.reload()
  const rows = page.locator('.el-table__body tr:visible, .m-item:visible')
  const dlg = page.getByRole('dialog', { name: '编辑规则' })
  const value = dlg.locator('.el-form-item').filter({ hasText: '值' })

  // 第一次打开就是 RULE-SET 规则
  await rows.filter({ hasText: 'local' }).getByRole('button', { name: '编辑' }).click()
  await expect(value).toContainText('local')
  await dlg.getByRole('button', { name: '取消' }).click()

  // 先打开 IP-CIDR 规则，再打开 RULE-SET 规则
  await rows.filter({ hasText: '10.255.0.0/16' }).getByRole('button', { name: '编辑' }).click()
  await expect(value.locator('input')).toHaveValue('10.255.0.0/16')
  await dlg.getByRole('button', { name: '取消' }).click()
  await rows.filter({ hasText: 'local' }).getByRole('button', { name: '编辑' }).click()
  await expect(value).toContainText('local')

  // 在对话框里把类型改掉，值清空
  await dlg.locator('.el-form-item').filter({ hasText: '类型' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ has: page.locator('.mono', { hasText: /^DOMAIN-SUFFIX$/ }) }).click()
  await expect(value.locator('input')).toHaveValue('')
  expect(errors).toEqual([])
})
