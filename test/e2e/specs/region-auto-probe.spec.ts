import { expect, test, type APIRequestContext } from '@playwright/test'
import { bar, envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

// 出口地区自动探测（决策 D41）：订阅「机场」探测过（有地区分组）后换了地址，新地址里没有日本的节点；
// 应用成功后管理服务在后台重新探测，日本分组被删掉，结果是一处未应用的修改。
test('改订阅地址并应用 → 后台自动重新探测 → 地区分组跟着变（未应用的修改）', async ({ page, request, playwright, baseURL }) => {
  test.setTimeout(90_000)
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  // 准备：添加订阅、应用、手动探测一次、再应用
  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subRegions } })).json()).ok).toBe(true)
  const added = await api.post('/api/subscriptions', { data: { name: '机场', url: env.subRegions, interval: 3600, enabled: true }, headers: { 'If-Match': String(await version(api)) } })
  expect(added.status(), await added.text()).toBe(200)
  const subId = (await added.json()).id as string
  expect(await (await api.post('/api/apply', { data: { message: '订阅' } })).text()).toContain('"ok":true')
  const probed = await api.post('/api/probe-regions', { data: { subscriptionId: subId }, headers: { 'If-Match': String(await version(api)) } })
  expect(await probed.text()).toContain('"ok":true')
  expect(await (await api.post('/api/apply', { data: { message: '地区分组' } })).text()).toContain('"ok":true')

  await page.goto('/#/groups')
  await page.reload()
  await expect(page.locator('.gname', { hasText: /^机场-日本$/ })).toBeVisible()

  // 换地址（服务端先拉取新地址暂存），然后在页面上应用
  expect((await (await api.post('/api/subscriptions/test', { data: { url: env.subRegionsMoved } })).json()).ok).toBe(true)
  const moved = await api.put(`/api/subscriptions/${subId}`, { data: { id: subId, name: '机场', url: env.subRegionsMoved, interval: 3600, enabled: true }, headers: { 'If-Match': String(await version(api)) } })
  expect(moved.status(), await moved.text()).toBe(200)
  await page.reload()
  await bar(page).getByRole('button', { name: '应用' }).click()
  const applyDlg = page.getByRole('dialog', { name: '应用配置' })
  await applyDlg.getByRole('button', { name: '应用' }).click()
  await expect(bar(page)).toContainText('运行版本 #4', { timeout: 30_000 })
  await applyDlg.getByRole('button', { name: '关闭', exact: true }).click({ timeout: 5_000 }).catch(() => undefined)

  // 后台探测完：不用刷新页面，状态栏就出现未应用的修改，分组卡片也跟着变——日本分组没了，香港分组还在
  await expect(bar(page)).toContainText('处修改未应用', { timeout: 30_000 })
  await expect(page.locator('.gname', { hasText: /^机场-香港$/ })).toBeVisible()
  await expect(page.locator('.gname', { hasText: /^机场-日本$/ })).toHaveCount(0)
  expect(errors).toEqual([])
})

test('高级页：自动探测的设置保存后立即生效，刷新后仍是保存的值', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/advanced')
  const card = page.getByTestId('probe-policy')
  await expect(card.getByTestId('probe-on-url-change')).toHaveClass(/is-checked/)
  await expect(card.getByTestId('probe-daily')).not.toHaveClass(/is-checked/)
  await expect(card.getByTestId('probe-daily-time')).toBeDisabled()
  await card.getByTestId('probe-daily').click()
  await card.getByTestId('probe-daily-time').fill('05:30')
  await card.getByTestId('probe-policy-save').click()
  await expect(page.getByText('已保存，立即生效')).toBeVisible()
  // 不经过草稿：状态栏不出现未应用的修改
  await expect(bar(page)).toContainText('配置与内核一致')
  await page.reload()
  await expect(card.getByTestId('probe-daily')).toHaveClass(/is-checked/)
  await expect(card.getByTestId('probe-daily-time')).toHaveValue('05:30')
  expect(errors).toEqual([])
})
