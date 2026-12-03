import { expect, test, type APIRequestContext } from '@playwright/test'
import { bar, envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

test('出口地区探测：经订阅里的节点读出出口地区，生成地区分组，应用后内核里有这些分组', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  // 添加有三个节点的订阅并应用（节点缓存写在内核的数据目录里）
  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subRegions } })).json()).ok).toBe(true)
  const r = await api.post('/api/subscriptions', { data: { name: '机场', url: env.subRegions, interval: 3600, enabled: true }, headers: { 'If-Match': String(await version(api)) } })
  expect(r.status(), await r.text()).toBe(200)
  expect(await (await api.post('/api/apply', { data: { message: '订阅' } })).text()).toContain('"ok":true')

  await page.goto('/#/groups')
  await page.reload()
  await page.getByRole('button', { name: '探测出口地区' }).click()
  const dlg = page.getByRole('dialog', { name: '探测出口地区' })
  // 还没应用的订阅不能探测：这里只有「机场」，已经应用，可以直接开始
  await expect(dlg.locator('.el-radio').filter({ hasText: '机场' })).not.toHaveClass(/is-disabled/)
  await dlg.getByRole('button', { name: '开始探测' }).click()
  const status = dlg.getByTestId('probe-status')
  await expect(status).toContainText('共 3 个节点：香港 1、日本 1、未知 1', { timeout: 30_000 })
  await expect(dlg.locator('.probe-report')).toContainText('机场-香港')
  await expect(dlg.locator('.probe-report')).toContainText('机场-日本')
  await expect(dlg.locator('.probe-report')).toContainText('机场-未分类')
  await expect(dlg.getByText('没探测到地区的 1 个节点在兜底分组里')).toBeVisible()
  await expect(dlg.locator('.probe-row').filter({ hasText: '神秘 01' }).locator('.el-tag')).toHaveText('未知')

  // 「去应用」直接开始应用（不用再确认）；成功又没有提示时对话框会自动关闭
  await dlg.getByRole('button', { name: '去应用' }).click()
  const applyDlg = page.getByRole('dialog', { name: '应用配置' })
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #3', { timeout: 30_000 })
  // 应用成功又没有提示时对话框会自动关闭；还开着就关掉
  await applyDlg.getByRole('button', { name: '关闭', exact: true }).click({ timeout: 5_000 }).catch(() => undefined)
  await expect(applyDlg).toHaveCount(0)

  // 分组卡片，编辑时名称是固定的
  const hk = page.locator('.gcard').filter({ has: page.locator('.gname', { hasText: /^机场-香港$/ }) })
  await expect(hk).toContainText('按出口地区自动生成')
  await expect(hk).toContainText('香港 01')
  await hk.getByRole('button', { name: '编辑' }).click()
  const drawer = page.locator('.group-drawer')
  await expect(drawer.getByRole('textbox', { name: '名称' })).toBeDisabled()
  await drawer.getByRole('button', { name: '取消' }).click()

  // 内核里确实有这些分组，成员是对的
  const proxies = (await (await api.get('/kernel/proxies')).json()).proxies as Record<string, { all?: string[]; type: string }>
  expect(proxies['机场-香港']).toMatchObject({ type: 'URLTest', all: ['香港 01'] })
  expect(proxies['机场-日本']).toMatchObject({ type: 'URLTest', all: ['日本 01'] })
  expect(proxies['机场-未分类']).toMatchObject({ type: 'Selector', all: ['神秘 01'] })
  expect(errors).toEqual([])
})

test('出口地区探测：还没应用的订阅不能探测；没有订阅时按钮置灰并说明原因', async ({ page, request }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  await page.goto('/#/groups')
  await expect(page.getByRole('button', { name: '探测出口地区' })).toBeDisabled()
  await page.getByRole('button', { name: '探测出口地区' }).hover()
  await expect(page.getByText('先添加订阅并应用一次，才能探测出口地区')).toBeVisible()

  // 添加订阅但不应用：能打开对话框，但这个订阅不能选
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  const add = page.getByRole('dialog', { name: '添加订阅' })
  await add.getByRole('textbox', { name: '名称' }).fill('机场')
  await add.getByRole('textbox', { name: '订阅地址' }).fill(env.subRegions)
  await add.getByRole('button', { name: '测试' }).click()
  await expect(add.getByText('解析成功：3 个节点')).toBeVisible()
  await add.getByRole('button', { name: '保存' }).click()
  await page.goto('/#/groups')
  await page.getByRole('button', { name: '探测出口地区' }).click()
  const dlg = page.getByRole('dialog', { name: '探测出口地区' })
  await expect(dlg.locator('.el-radio').filter({ hasText: '机场' })).toHaveClass(/is-disabled/)
  await expect(dlg.getByText('应用之后才能探测')).toBeVisible()
  await expect(dlg.getByRole('button', { name: '开始探测' })).toBeDisabled()
  expect(errors).toEqual([])
})
