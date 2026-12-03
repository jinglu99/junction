import { expect, test } from '@playwright/test'
import { PUBLIC_PORT, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

const pub = `http://127.0.0.1:${PUBLIC_PORT}`

test('公网访问：开启并设置订阅端口 → 配置示例 → 未允许的链接 404 → 允许后公网可拉取 → 可达检测给出原因 → 关闭后端口停止', async ({ page, request }) => {
  const errors = watchConsole(page)
  await login(page)
  await page.goto('/#/exports')

  await page.getByRole('button', { name: '新建导出链接' }).first().click()
  const createDlg = page.getByRole('dialog', { name: '新建导出链接' })
  await createDlg.getByPlaceholder('例如 我的 iPhone').fill('出门手机')
  await createDlg.getByRole('button', { name: '创建' }).click()
  const card = page.locator('.link', { hasText: '出门手机' })
  await expect(card).toBeVisible()
  const linkSwitch = card.getByRole('switch', { name: '出门手机 允许公网访问' })
  // 开关的 input 是隐藏的，点击它外层的 .el-switch
  const clickSwitch = (name: string) => page.locator('.el-switch', { has: page.getByRole('switch', { name }) }).click()

  // 未开启：链接的公网开关和检测按钮置灰
  const pa = page.locator('.public-card')
  await expect(pa.getByText('未开启', { exact: true })).toBeVisible()
  await expect(linkSwitch).toBeDisabled()
  await expect(pa.getByRole('button', { name: '检测公网可达' })).toBeDisabled()

  // 填错地址即时提示，不能保存
  await clickSwitch('开启公网访问')
  const baseUrl = pa.getByPlaceholder('https://sub.example.com')
  await baseUrl.fill('http://sub.example.com')
  await expect(pa.getByText('公网地址必须是 https:// 开头')).toBeVisible()
  await expect(pa.getByRole('button', { name: '保存' })).toBeDisabled()

  // 公网地址指向一个没有反向代理的端口，用来验证可达检测的失败说明
  await baseUrl.fill('https://127.0.0.1:1')
  const listen = pa.locator('.listen-input input')
  await listen.fill(`127.0.0.1:${PUBLIC_PORT}`)
  await expect(pa.locator('pre.sample')).toContainText(`reverse_proxy 127.0.0.1:${PUBLIC_PORT}`)
  await pa.getByRole('radio', { name: 'nginx' }).click({ force: true })
  await expect(pa.locator('pre.sample')).toContainText(`proxy_pass http://127.0.0.1:${PUBLIC_PORT};`)
  await expect(pa.locator('pre.sample')).toContainText('location / { return 404; }')
  await pa.getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('已保存，记得为需要的链接打开「允许公网访问」')).toBeVisible()
  await expect(pa.getByText('已开启', { exact: true })).toBeVisible()
  await expect(pa).toContainText(`订阅端口监听 127.0.0.1:${PUBLIC_PORT}`)

  // 订阅端口只有 /sub/:token；链接还没允许公网时也是 404
  const links: Array<{ token: string }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  const token = links[0].token
  for (const p of ['/', '/api/state', '/kernel/version', `/sub/${token}`]) {
    expect((await request.get(pub + p)).status(), p).toBe(404)
  }

  // 允许公网：卡片出现公网链接，二维码换成公网链接，公网端口可拉取
  await expect(linkSwitch).toBeEnabled()
  await clickSwitch('出门手机 允许公网访问')
  await expect(page.getByText('已允许公网访问')).toBeVisible()
  await expect(card).toContainText('https://127.0.0.1:1/sub/')
  await expect(card).not.toContainText(token)
  await expect(card.getByText('公网 · 点击放大')).toBeVisible()
  const resp = await request.get(`${pub}/sub/${token}`)
  expect(resp.status()).toBe(200)
  expect(await resp.text()).toContain('mixed-port:')

  // 可达检测：连不上时给出原因和处理办法
  await pa.getByRole('button', { name: '检测公网可达' }).click()
  await expect(pa.getByText('公网不可达')).toBeVisible({ timeout: 15_000 })
  await expect(pa).toContainText('连接被拒绝')
  await expect(pa).toContainText('检查反向代理是否在运行')

  // 刷新后设置和统计仍在
  await page.reload()
  await expect(pa.getByText('已开启', { exact: true })).toBeVisible()
  await expect(card).toContainText('（公网 1 次）')

  // 关闭公网访问：订阅端口停止，链接只剩局域网
  await clickSwitch('开启公网访问')
  await pa.getByRole('button', { name: '保存' }).click()
  await expect(page.getByText('已保存，订阅端口已关闭')).toBeVisible()
  await expect(card).not.toContainText('https://127.0.0.1:1/sub/')
  await expect(card.getByText('局域网 · 点击放大')).toBeVisible()
  await expect(linkSwitch).toBeDisabled()
  await expect(request.get(`${pub}/sub/${token}`)).rejects.toThrow()

  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
  expect(overflow).toBe(false)
  expect(errors).toEqual([])
})
