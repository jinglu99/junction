import { expect, test } from '@playwright/test'
import { login, reset, watchConsole } from './helpers'

test.beforeEach(async ({ request }) => reset(request))

// 对话框和抽屉的宽度是写死的，手机上要靠全局样式限制在屏幕内；电脑上宽度本来就够，只测手机。
test('手机布局：对话框和抽屉不超出屏幕，按钮都点得到', async ({ page }) => {
  test.skip(test.info().project.name !== 'mobile', '只看手机')
  const errors = watchConsole(page)
  await login(page)
  const viewport = page.viewportSize()!
  const edge = async (locator: ReturnType<typeof page.locator>, side: 'left' | 'right') => {
    const box = await locator.boundingBox()
    if (!box) throw new Error('元素不可见')
    return side === 'left' ? box.x : box.x + box.width
  }
  // 等入场动画结束后再量：左右两边都在屏幕内
  const inside = async (locator: ReturnType<typeof page.locator>) => {
    await expect.poll(() => edge(locator, 'left')).toBeGreaterThanOrEqual(0)
    await expect.poll(() => edge(locator, 'right')).toBeLessThanOrEqual(viewport.width + 0.5)
  }
  const panel = (dialog: ReturnType<typeof page.getByRole>) => dialog.locator('.el-dialog, .el-drawer')

  await page.goto('/#/rules')
  await page.getByRole('button', { name: '新增规则' }).click()
  const rule = page.getByRole('dialog', { name: '新增规则' })
  // role=dialog 的元素是铺满屏幕的容器，量的是里面的对话框本身
  await inside(panel(rule))
  expect((await panel(rule).boundingBox())!.width).toBeLessThan(viewport.width)
  await inside(rule.getByRole('button', { name: '保存' }))
  await rule.getByPlaceholder('example.com').fill('a.com')
  await rule.getByRole('button', { name: '保存' }).click()
  await expect(rule).not.toBeVisible() // 点得到保存，并且保存成功后对话框关闭
  await page.goto('/#/groups')
  await page.getByRole('button', { name: '新增分组' }).click()
  const drawer = page.locator('.group-drawer') // 这个样式类就在抽屉面板上
  await inside(drawer)
  await inside(drawer.getByRole('button', { name: '保存' }))
  await drawer.getByRole('button', { name: '取消' }).click()
  await expect(drawer).not.toBeVisible()

  await page.locator('.bar').getByRole('button', { name: '应用' }).click()
  const apply = page.getByRole('dialog', { name: '应用配置' })
  await inside(panel(apply))
  expect(errors).toEqual([])
})
