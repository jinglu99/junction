import { defineConfig, devices } from '@playwright/test'

const port = Number(process.env.E2E_PORT || 4173)

export default defineConfig({
  testDir: 'specs',
  outputDir: 'artifacts/playwright',
  // 所有用例共用一套 junction + mihomo，每个用例开始前经控制端口重置数据，所以串行执行。
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['github'], ['list']] : 'list',
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'] } },
    { name: 'mobile', use: { ...devices['Pixel 7'] } },
  ],
  // 假服务器 + 真实 mihomo + 真实 junction serve；需要 MIHOMO_BIN、JUNCTION_BIN（make e2e 会设置）。
  webServer: {
    command: 'go run ./test/e2e/harness/cmd/e2e-env',
    cwd: '../..',
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: 'pipe',
  },
})
