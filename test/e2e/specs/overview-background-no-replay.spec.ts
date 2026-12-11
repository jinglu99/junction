import { expect, test, type Page } from '@playwright/test'
import { login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

const setHidden = (page: Page, hidden: boolean) =>
  page.evaluate((h) => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => h })
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (h ? 'hidden' : 'visible') })
    document.dispatchEvent(new Event('visibilitychange'))
  }, hidden)

// 页面里流量通道的 readyState（0 连接中、1 已连上、2 关闭中、3 已关闭）；浏览器发起关闭后就不再处理收到的帧
const trafficStates = (page: Page) =>
  page.evaluate(() => (window as unknown as { __traffic: WebSocket[] }).__traffic.map((s) => s.readyState))

test('概览切到后台时断开实时流量，切回来重新连上，不回放后台期间的数据', async ({ page }) => {
  const errors = watchConsole(page)
  await page.addInitScript(() => {
    const Native = window.WebSocket
    const list: WebSocket[] = []
    ;(window as unknown as { __traffic: WebSocket[] }).__traffic = list
    window.WebSocket = class extends Native {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols)
        if (String(url).includes('/kernel/traffic')) list.push(this)
      }
    }
  })
  await login(page)
  await page.goto('/#/overview')
  await expect(page.getByText('运行中', { exact: true })).toBeVisible()
  await expect.poll(() => trafficStates(page)).toEqual([1])

  await setHidden(page, true)
  await expect.poll(async () => (await trafficStates(page))[0]).toBeGreaterThanOrEqual(2)
  await page.waitForTimeout(1500)
  expect(await trafficStates(page)).toHaveLength(1)

  await setHidden(page, false)
  await expect.poll(async () => (await trafficStates(page))[1]).toBe(1)
  await expect(page.getByText('运行中', { exact: true })).toBeVisible()
  expect(errors).toEqual([])
})
