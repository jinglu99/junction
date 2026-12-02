import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { envInfo, login, PASSWORD, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function kernelMode(api: APIRequestContext): Promise<string> {
  return ((await (await api.get('/kernel/configs')).json()).mode as string).toLowerCase()
}
/** 点选页面上的单选按钮（原始的 radio 输入框藏在按钮文字后面，要点文字）。 */
const pick = (page: Page, name: string) => page.locator('.el-radio-button').filter({ hasText: new RegExp(`^${name}$`) }).click()

test('设置页：临时改运行模式和日志级别立即生效，概览页跟着变', async ({ page, playwright, baseURL }) => {
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  expect(await kernelMode(api)).toBe('rule')

  await page.goto('/#/settings')
  const radio = (name: string) => page.getByRole('radio', { name })
  await expect(radio('规则')).toBeChecked()
  await pick(page, '全局')
  await expect(page.getByText('已生效（临时）')).toBeVisible()
  await expect(page.getByText('临时：配置里是规则')).toBeVisible()
  await expect.poll(() => kernelMode(api)).toBe('global')
  await page.goto('/#/overview')
  await expect(page.locator('.card').filter({ hasText: '内核状态' })).toContainText('全局')

  await page.goto('/#/settings')
  await pick(page, '直连')
  await expect.poll(() => kernelMode(api)).toBe('direct')
  await page.locator('.el-form-item').filter({ hasText: '日志级别' }).locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: 'debug' }).click()
  await expect(page.getByText('临时：配置里是 info')).toBeVisible()
  expect(errors).toEqual([])
})

test('设置页：重启内核要二次确认；重启后临时的运行参数恢复为配置里的值，流量照常', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  await page.goto('/#/settings')
  await pick(page, '全局')
  await expect.poll(() => kernelMode(api)).toBe('global')

  await page.getByText('危险操作').click()
  const boxes = page.locator('.el-message-box')
  // 第一道确认里点取消：什么都不发生
  await page.getByRole('button', { name: '重启内核' }).click()
  await expect(boxes).toHaveCount(1)
  await expect(boxes).toContainText('所有连接都会断开')
  await boxes.getByRole('button', { name: '取消' }).click()
  await expect(boxes).toHaveCount(0)
  expect(await kernelMode(api)).toBe('global')

  // 第二道确认要输入「重启」；第一个对话框淡出期间页面上会同时有两个，取最后打开的那个
  await page.getByRole('button', { name: '重启内核' }).click()
  await expect(boxes).toHaveCount(1)
  await boxes.getByRole('button', { name: '继续' }).click()
  const prompt = boxes.last()
  await expect(prompt).toContainText('请输入「重启」')
  await prompt.locator('input').fill('重启')
  await prompt.getByRole('button', { name: '重启内核' }).click()
  await expect(page.getByText('内核已重启')).toBeVisible({ timeout: 60_000 })
  await expect.poll(() => kernelMode(api)).toBe('rule')
  await expect(page.getByRole('radio', { name: '规则' })).toBeChecked()
  await expect(page.getByText('临时：配置里是规则')).toHaveCount(0)
  expect(await probe(request)).toBe(true)
  expect(errors).toEqual([])
})

test('设置页：DNS 查询经内核的上游解析；维护操作；未接入的功能置灰并说明原因', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  // 把内核的 DNS 上游指到测试环境的应答器
  const wk = await (await api.get('/api/working')).json()
  const base = { ...wk.snapshot.baseSettings, dns: { ...wk.snapshot.baseSettings.dns, nameservers: [env.dnsAddr] } }
  const put = await api.put('/api/base-settings', { data: base, headers: { 'If-Match': String(wk.version) } })
  expect(put.status(), await put.text()).toBe(200)
  expect(await (await api.post('/api/apply', { data: { message: 'dns' } })).text()).toContain('"ok":true')

  await page.goto('/#/settings')
  await page.reload()
  const card = page.locator('.card').filter({ hasText: 'DNS 查询' })
  const input = card.getByPlaceholder('域名，例如 www.google.com')
  await input.fill('example.com')
  await card.getByRole('button', { name: '查询' }).click()
  await expect(card.locator('.el-table__body tr')).toContainText('127.0.0.1')
  await expect(card.locator('.el-table__body tr')).toContainText('A')
  // 应答器对其他类型给空应答
  await card.locator('.el-select').click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: 'MX' }).click()
  await card.getByRole('button', { name: '查询' }).click()
  await expect(card.getByText('没有 MX 记录')).toBeVisible()

  await page.getByRole('button', { name: '清空 DNS 缓存' }).click()
  await expect(page.getByText('DNS 缓存已清空')).toBeVisible()
  // 当前 DNS 模式是 redir-host：没有 fake-ip 缓存可清
  await expect(page.getByRole('button', { name: '清空 fake-ip 缓存' })).toBeDisabled()
  await page.getByRole('button', { name: '清空 fake-ip 缓存' }).hover()
  await expect(page.getByText('当前 DNS 模式是 redir-host，没有 fake-ip 缓存', { exact: false })).toBeVisible()

  // 还没接入的功能：置灰，并在旁边或悬停时说明原因
  await expect(page.getByText('在线更新到新版本、回滚到已安装的版本和更新历史将在 M4 接入。')).toBeVisible()
  await expect(page.getByRole('button', { name: '检查更新' })).toBeDisabled()
  await expect(page.getByText('sing-box', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '切换到 sing-box' }).hover()
  await expect(page.getByText('sing-box 适配器将在 M6 接入', { exact: false })).toBeVisible()
  await expect(page.getByRole('button', { name: '切换到 sing-box' })).toBeDisabled()
  expect(errors).toEqual([])
})
