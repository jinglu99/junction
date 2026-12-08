import { describe, expect, it } from 'vitest'
import { CONFIG_PAGES, configPages } from './pages'

describe('configPages', () => {
  it('桌面版没有导出页，入站页照常显示', () => {
    expect(configPages(false)).toEqual(CONFIG_PAGES)
    expect(configPages(true).map((p) => p.path)).not.toContain('/exports')
    expect(configPages(true).map((p) => p.path)).toContain('/inbounds')
    expect(configPages(true)).toHaveLength(CONFIG_PAGES.length - 1)
  })
})
