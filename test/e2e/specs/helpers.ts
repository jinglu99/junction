import { expect, type APIRequestContext, type Page } from '@playwright/test'

const CONTROL = `http://127.0.0.1:${process.env.E2E_CONTROL_PORT || 4174}`
export const PASSWORD = 'e2e-password'
/** 页面上给订阅端口选的监听端口：紧挨着控制端口，多个工作区并行跑时各自错开 */
export const PUBLIC_PORT = Number(process.env.E2E_CONTROL_PORT || 4174) + 1

/** 重建数据（工作副本只有两条规则，已应用为版本 #1）并重启 junction；docker 为真时按 docker 部署（不支持 TUN）启动。 */
/** 桌面版的 token（与 e2e-env 一致）。 */
export const DESKTOP_TOKEN = 'e2e-desktop-token-0123456789abcdef'

export async function reset(request: APIRequestContext, opts: { docker?: boolean; desktop?: boolean } = {}) {
  const q = opts.docker ? '?tun=off' : opts.desktop ? '?mode=desktop' : ''
  const r = await request.post(`${CONTROL}/reset${q}`)
  expect(r.status(), await r.text()).toBe(204)
}

/** 经内核 mixed 端口访问本机假目标网站，返回是否成功。 */
export async function probe(request: APIRequestContext): Promise<boolean> {
  const r = await request.get(`${CONTROL}/probe`)
  return (await r.json()).ok
}

/** 结束内核进程：之后内核 API 和代理端口都不通，直到 startKernel。 */
export async function stopKernel(request: APIRequestContext): Promise<void> {
  const r = await request.post(`${CONTROL}/kernel/stop`)
  expect(r.status(), await r.text()).toBe(204)
}

/** 暂停内核进程：进程还在，但 API 和代理端口都不应答（“进程在运行但不响应”）。下一个用例开始时会重置。 */
export async function freezeKernel(request: APIRequestContext): Promise<void> {
  const r = await request.post(`${CONTROL}/kernel/freeze`)
  expect(r.status(), await r.text()).toBe(204)
}

/** 停掉内核之后，用同样的配置和端口再启动它。 */
export async function startKernel(request: APIRequestContext): Promise<void> {
  const r = await request.post(`${CONTROL}/kernel/start`)
  expect(r.status(), await r.text()).toBe(204)
}

/** 收集控制台错误；用例结束时断言为空。 */
export function watchConsole(page: Page): string[] {
  const errors: string[] = []
  page.on('console', (msg) => {
    // 接口按设计返回的 4xx（未登录、冲突、校验失败）浏览器也会记一条资源加载错误，不算页面错误
    if (msg.type() === 'error' && !/status of 4\d\d/.test(msg.text())) errors.push(msg.text())
  })
  page.on('pageerror', (err) => errors.push(err.message))
  return errors
}

/** 配置页顶部的状态栏 */
export const bar = (page: Page) => page.locator('.bar')

export async function login(page: Page) {
  await page.goto('/#/login')
  await page.getByPlaceholder('管理密码').fill(PASSWORD)
  await page.getByRole('button', { name: '登录' }).click()
  await expect(page).toHaveURL(/#\/rules/)
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #1')
}

/** 测试环境的假订阅地址、测速地址、DNS 应答器地址和订阅节点的连接计数。 */
export async function envInfo(request: APIRequestContext): Promise<{ subOK: string; sub404: string; subHTML: string; nodeHits: number; ruleSetURL: string; testUrl: string; dnsAddr: string; subRegions: string; subRegionsMoved: string; kernelVersion: string; previousVersion: string }> {
  return (await request.get(`${CONTROL}/env`)).json()
}

/** 经内核建立一条保持打开的连接；返回本地地址。 */
export async function hold(request: APIRequestContext): Promise<string> {
  const r = await request.post(`${CONTROL}/hold`)
  expect(r.status(), await r.text()).toBe(200)
  return (await r.json()).local
}

/** hold 建立的连接是否还开着。 */
export async function holding(request: APIRequestContext): Promise<boolean> {
  return (await (await request.get(`${CONTROL}/hold`)).json()).open
}
