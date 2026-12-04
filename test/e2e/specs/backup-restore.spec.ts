import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { envInfo, login, PASSWORD, probe, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext | Page['request']): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

/** 经接口准备并应用：一个订阅和引用它的分组「代理」。返回订阅 ID。 */
async function addSubscription(api: APIRequestContext, url: string): Promise<string> {
  expect((await (await api.post('/api/subscriptions/test', { data: { url } })).json()).ok).toBe(true)
  const r = await api.post('/api/subscriptions', { data: { name: '机场', url, interval: 3600, enabled: true }, headers: { 'If-Match': String(await version(api)) } })
  expect(r.status(), await r.text()).toBe(200)
  const sub = (await r.json()).id as string
  const g = await api.post('/api/groups', { data: { name: '代理', type: 'select', members: ['DIRECT'], providers: [sub] }, headers: { 'If-Match': String(await version(api)) } })
  expect(g.status(), await g.text()).toBe(200)
  const applied = await api.post('/api/apply', { data: { message: '加订阅' } })
  expect(await applied.text()).toContain('"ok":true')
  return sub
}

const dialog = (page: Page) => page.getByRole('dialog', { name: '导入备份' })

/** 在设置页导入一个文件，并确认。 */
async function importFile(page: Page, name: string, buffer: Buffer) {
  await dialog(page).getByTestId('backup-file').setInputFiles({ name, mimeType: 'application/octet-stream', buffer })
  await dialog(page).getByTestId('backup-import').click()
  await page.locator('.el-message-box').getByRole('button', { name: '导入' }).click()
}

test('备份与恢复：下载备份 → 删掉订阅并应用 → 导入备份 → 配置回到备份时的样子，订阅重新拉取，内核里又有「代理」分组', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const subURL = (await envInfo(request)).subOK
  const sub = await addSubscription(api, subURL)

  await page.goto('/#/settings')
  await page.reload()
  // 下载备份：文件名带时间
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByTestId('backup-download').click()])
  expect(download.suggestedFilename()).toMatch(/^junction-backup-\d{8}-\d{6}\.db$/)
  const backup = readFileSync((await download.path())!)
  await expect(page.getByText('已下载')).toBeVisible()

  // 备份之后把订阅和分组删掉并应用（内核会一并清掉这个订阅的缓存，相当于换了一台机器）
  for (const [method, path] of [['DELETE', `/api/groups/${(await (await api.get('/api/working')).json()).snapshot.groups[0].id}`], ['DELETE', `/api/subscriptions/${sub}`]] as const) {
    const r = await api.fetch(path, { method, headers: { 'If-Match': String(await version(api)) } })
    expect(r.status(), await r.text()).toBe(200)
  }
  expect(await (await api.post('/api/apply', { data: { message: '删订阅' } })).text()).toContain('"ok":true')
  expect(Object.keys((await (await page.request.get('/kernel/proxies')).json()).proxies)).not.toContain('代理')

  // 导入备份：选文件 → 二次确认 → 进度 → 完成
  await page.getByTestId('backup-open').click()
  await expect(dialog(page)).toContainText('登录密码和内核 secret 保持本机的不变')
  await importFile(page, 'junction-backup.db', backup)
  await expect(dialog(page).getByText('已导入备份')).toBeVisible({ timeout: 30_000 })
  await expect(dialog(page)).toContainText('版本 #2')
  await dialog(page).getByRole('button', { name: '关闭', exact: true }).click()

  // 配置回到备份时的样子：已应用版本 #2，没有多出来的历史，工作副本与内核一致
  await expect(page.getByText('配置版本').locator('..')).toContainText('#2')
  const revisions = (await (await page.request.get('/api/revisions')).json()) as { id: number; message: string }[]
  expect(revisions.map((r) => r.message)).toEqual(['加订阅', '初始配置'])
  const state = await (await page.request.get('/api/state')).json()
  expect(state.appliedRevisionId).toBe(2)
  expect(state.pending).toEqual([])
  // 登录还有效（密码是本机的），订阅重新拉取过，内核里又有「代理」分组
  const working = (await (await page.request.get('/api/working')).json()).snapshot
  expect(working.subscriptions.map((x: { name: string }) => x.name)).toEqual(['机场'])
  expect(working.groups.map((x: { name: string }) => x.name)).toEqual(['代理'])
  expect(Object.keys((await (await page.request.get('/kernel/proxies')).json()).proxies)).toContain('代理')
  expect(await probe(request)).toBe(true)
  expect(errors).toEqual([])
})

test('备份与恢复：不是备份的文件被拒绝并说明原因，配置不变', async ({ page }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/settings')
  await page.getByTestId('backup-open').click()
  await importFile(page, 'x.db', Buffer.from('这不是数据库'))
  await expect(dialog(page).getByText('没有导入，一切保持原样')).toBeVisible()
  await expect(dialog(page)).toContainText('不是 Junction 的备份文件')
  // 还停在选文件的界面，可以换个文件再试
  await expect(dialog(page).getByTestId('backup-pick')).toHaveText('重新选择')
  await expect(dialog(page)).toContainText('x.db')
  const state = await (await page.request.get('/api/state')).json()
  expect(state.appliedRevisionId).toBe(1)
  expect(state.workingVersion).toBe(1)
  expect(errors.filter((e) => !e.includes('status of 422'))).toEqual([])
})
