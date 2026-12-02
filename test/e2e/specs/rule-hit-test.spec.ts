import { expect, test, type APIRequestContext } from '@playwright/test'
import { envInfo, login, PASSWORD, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

async function version(api: APIRequestContext): Promise<number> {
  return (await (await api.get('/api/working')).json()).version
}

// 规则：853 端口拒绝 → 本机网段直连 → e2e.test 拒绝 → 兜底直连
const rules = [
  { id: 'r-port', order: 1, type: 'DST-PORT', value: '853', target: 'REJECT', noResolve: false, enabled: true, note: '阻止 DoT' },
  { id: 'r-lan', order: 2, type: 'IP-CIDR', value: '127.0.0.0/8', target: 'DIRECT', noResolve: true, enabled: true, note: '本机' },
  { id: 'r-dom', order: 3, type: 'DOMAIN-SUFFIX', value: 'e2e.test', target: 'REJECT', noResolve: false, enabled: true, note: '' },
  { id: 'r-match', order: 4, type: 'MATCH', value: '', target: 'DIRECT', noResolve: false, enabled: true, note: '' },
]

test('规则命中测试：输入域名或 IP，显示内核命中的规则和出口（连接成功、被拒绝、连接失败）', async ({ page, request, playwright, baseURL }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  // 假目标网站 127.0.0.1:端口，用来得到“连接成功”
  const fake = env.subOK.replace(/^http:\/\//, '').split('/')[0]
  await login(page)
  const api = await playwright.request.newContext({ baseURL })
  await api.post('/api/login', { data: { password: PASSWORD } })
  const wk = await (await api.get('/api/working')).json()
  const put = await api.put('/api/rules', { data: rules, headers: { 'If-Match': String(wk.version) } })
  expect(put.status(), await put.text()).toBe(200)
  expect(await (await api.post('/api/apply', { data: { message: '命中测试用' } })).text()).toContain('"ok":true')

  await page.goto('/#/rules')
  await page.reload()
  await expect(page.locator('.bar')).toContainText('运行版本 #2')
  const card = page.locator('.test-card')
  const input = card.getByPlaceholder('输入域名或 IP，测试会命中哪条规则，例如 api.anthropic.com:443')
  const result = card.getByTestId('rule-test-result')
  const test = async (text: string) => {
    await input.fill(text)
    await card.getByRole('button', { name: '测试' }).click()
  }

  // 连接成功：命中本机网段规则，走 DIRECT
  await test(fake)
  await expect(result).toContainText('连接成功', { timeout: 20_000 })
  await expect(result).toContainText('#2 IP-CIDR,127.0.0.0/8 → DIRECT')
  await expect(result).toContainText('DIRECT')
  await card.getByRole('button', { name: '定位' }).click()
  await expect(page.locator('.row-hit')).toContainText('127.0.0.0/8')

  // 被端口规则拒绝
  await test('127.0.0.1:853')
  await expect(result).toContainText('已拒绝', { timeout: 20_000 })
  await expect(result).toContainText('#1 DST-PORT,853 → REJECT')
  await expect(result).toContainText('REJECT')

  // 没有规则命中、走兜底：域名解析不了所以连接失败，但命中的规则照样读得出来（来自内核日志）
  await test('unresolvable.example:443')
  await expect(result).toContainText('连接失败', { timeout: 20_000 })
  await expect(result).toContainText('#4 MATCH → DIRECT')

  // 输入不合法时当场提示，不发请求
  await test('https://a.com')
  await expect(card.getByText('只填域名或 IP，不要带 http:// 和路径')).toBeVisible()
  await expect(result).toHaveCount(0)
  expect(errors).toEqual([])
})
