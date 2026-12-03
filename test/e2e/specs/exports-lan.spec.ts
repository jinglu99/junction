import fs from 'node:fs/promises'
import { expect, test } from '@playwright/test'
import { bar, envInfo, login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

test('导出链接：新建、二维码、预览打码与确认显示节点、下载、局域网 /sub/:token 拉取、重置与删除失效', async ({ page, request }) => {
  const errors = watchConsole(page)
  const env = await envInfo(request)
  const subUrl = `${env.subOK}?token=secret9876`

  await login(page)

  // 先添加一条带 token 查询参数的订阅并应用，使运行中的版本 #2 含有订阅且服务端已拉到节点
  await page.goto('/#/subscriptions')
  await page.getByRole('button', { name: '添加订阅' }).first().click()
  const subDlg = page.getByRole('dialog', { name: '添加订阅' })
  await subDlg.getByRole('textbox', { name: '名称' }).fill('主力机场')
  await subDlg.getByRole('textbox', { name: '订阅地址' }).fill(subUrl)
  await subDlg.getByRole('button', { name: '测试' }).click()
  await expect(subDlg.getByText('解析成功：1 个节点')).toBeVisible()
  await subDlg.getByRole('button', { name: '保存' }).click()

  await bar(page).getByRole('button', { name: '应用' }).click()
  await page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '应用' }).click()
  await expect(bar(page)).toContainText('配置与内核一致 · 运行版本 #2', { timeout: 30_000 })
  const closeApply = page.getByRole('dialog', { name: '应用配置' }).getByRole('button', { name: '关闭', exact: true })
  if (await closeApply.isVisible()) await closeApply.click()

  // 进入导出页，公网访问默认未开启；移动端无横向滚动
  await page.goto('/#/exports')
  await expect(page.locator('.public-card').getByText('未开启', { exact: true })).toBeVisible()
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
  expect(overflow).toBe(false)

  // 新建导出链接（默认不含 TUN）
  await page.getByRole('button', { name: '新建导出链接' }).first().click()
  const createDlg = page.getByRole('dialog', { name: '新建导出链接' })
  await createDlg.getByPlaceholder('例如 我的 iPhone').fill('我的手机')
  await createDlg.getByRole('button', { name: '创建' }).click()

  const card = page.locator('.link').filter({ hasText: '我的手机' })
  await expect(card).toContainText('仅代理端口')
  await expect(card).toContainText('还没有被拉取过')
  await expect(card.locator('.url')).toContainText('…')

  // 二维码已渲染且可点击放大
  const qrImg = card.locator('.qr img')
  await expect(qrImg).toHaveAttribute('src', /^data:image\/png;base64,/)
  await card.locator('.qr').click()
  const qrDlg = page.getByRole('dialog', { name: '扫码导入：我的手机' })
  await expect(qrDlg.locator('img')).toBeVisible()
  await qrDlg.locator('.el-dialog__headerbtn').click()

  // 预览：节点以 inline 写入、不带原始订阅地址；默认只显示节点名称和类型，确认后显示完整节点
  await card.getByRole('button', { name: '预览' }).click()
  const drawer = page.locator('.el-drawer:visible')
  const pv = drawer.locator('.cm-content')
  await expect(drawer).toContainText('来自运行中的版本 #2')
  await expect(pv).toContainText('type: inline')
  await expect(pv).toContainText('测试节点 A')
  await expect(pv).toContainText("server: '******'")
  await expect(pv).not.toContainText('secret9876')
  await expect(pv).toContainText('127.0.0.1:1053')
  await expect(pv).not.toContainText('external-controller')

  const revealSwitch = drawer.locator('.pv-bar .el-switch')
  await revealSwitch.click()
  await page.locator('.el-message-box').getByRole('button', { name: '取消' }).click()
  await expect(pv).toContainText("server: '******'")

  await revealSwitch.click()
  await page.locator('.el-message-box').getByRole('button', { name: '显示' }).click()
  await expect(pv).toContainText('server: 127.0.0.1')
  await expect(pv).not.toContainText('secret9876')
  await drawer.locator('.el-drawer__close-btn').click()

  // 下载文件：文件名 Junction.yaml，含完整节点、不含原始订阅地址和旁路由控制字段
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    card.getByRole('button', { name: '下载文件' }).click(),
  ])
  expect(download.suggestedFilename()).toBe('Junction.yaml')
  const dlPath = await download.path()
  expect(dlPath).toBeTruthy()
  const dlText = await fs.readFile(dlPath!, 'utf8')
  expect(dlText).toContain('type: inline')
  expect(dlText).toContain('server: 127.0.0.1')
  expect(dlText).not.toContain('secret9876')
  expect(dlText).toContain('allow-lan: false')
  expect(dlText).not.toContain('secret:')
  expect(dlText).not.toContain('exclude-uid')
  expect(dlText).not.toContain('\ntun:\n')

  // 用不带 Cookie 的裸客户端拉取局域网 /sub/:token
  const exportsList: Array<{ id: string; token: string }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  expect(exportsList).toHaveLength(1)
  const firstToken = exportsList[0].token

  const subResp = await request.get(`/sub/${firstToken}`)
  expect(subResp.status()).toBe(200)
  expect(subResp.headers()['profile-update-interval']).toBe('24')
  expect(subResp.headers()['content-disposition']).toContain('Junction.yaml')
  expect(await subResp.text()).toBe(dlText)

  // 重新打开导出页查看拉取记录统计
  await page.reload()
  await expect(card).toContainText('局域网 127.0.0.1 · 共 1 次')

  // 开启「包含 TUN」后，/sub/:token 返回通用客户端 TUN 配置且不含 exclude-uid / auto-redirect
  await card.getByRole('button', { name: '设置' }).click()
  const editDlg = page.getByRole('dialog', { name: '链接设置' })
  await editDlg.locator('.el-switch').click()
  await editDlg.getByRole('button', { name: '保存' }).click()
  await expect(card).toContainText('含 TUN')

  const tunText = await (await request.get(`/sub/${firstToken}`)).text()
  expect(tunText).toContain('\ntun:\n')
  expect(tunText).not.toContain('exclude-uid')
  expect(tunText).not.toContain('auto-redirect')

  // 重置链接：旧链接立即 404，新链接 200 且计数归零
  await card.getByRole('button', { name: '重置链接' }).click()
  await page.locator('.el-popconfirm:visible', { hasText: '重置后旧链接立即失效' }).getByRole('button', { name: '确定' }).click()
  await expect(card).toContainText('还没有被拉取过')
  expect((await request.get(`/sub/${firstToken}`)).status()).toBe(404)

  const afterReset: Array<{ id: string; token: string }> = await page.evaluate(async () => (await fetch('/api/exports')).json())
  const secondToken = afterReset[0].token
  expect(secondToken).not.toBe(firstToken)
  expect((await request.get(`/sub/${secondToken}`)).status()).toBe(200)

  // 删除链接：列表为空，新链接也立即 404
  await card.getByRole('button', { name: '删除' }).click()
  await page.locator('.el-popconfirm:visible', { hasText: '删除后链接立即失效' }).getByRole('button', { name: '确定' }).click()
  await expect(page.getByText('还没有导出链接')).toBeVisible()
  expect((await request.get(`/sub/${secondToken}`)).status()).toBe(404)

  expect(errors).toEqual([])
})
