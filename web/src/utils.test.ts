import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  autoRestartText,
  delayClass,
  finishKernelUpdateSteps,
  probeSummary,
  fmtAgo,
  fmtBytes,
  fmtDuration,
  fmtInterval,
  fmtSpan,
  fmtSpeed,
  fmtTime,
  kernelAlert,
  kernelVersionAction,
  kernelUpdateSummary,
  kernelVersionsSummary,
  mergeKernelUpdateEvent,
  newestKernelVersion,
  releaseNotesText,
  updateCheckText,
  type KernelUpdateStepItem,
} from './utils'
import type { KernelUpdateEvent } from './api/server'

describe('fmtBytes', () => {
  it.each([
    [0, '0 B'],
    [512, '512 B'],
    [1024, '1.0 KB'],
    [1536, '1.5 KB'],
    [5 * 1024 ** 2, '5.0 MB'],
    [3 * 1024 ** 3, '3.0 GB'],
    [2 * 1024 ** 5, '2048.0 TB'],
  ])('%d → %s', (n, want) => {
    expect(fmtBytes(n)).toBe(want)
  })

  it('可指定小数位', () => {
    expect(fmtBytes(1536, 2)).toBe('1.50 KB')
  })

  it('fmtSpeed 追加 /s', () => {
    expect(fmtSpeed(2048)).toBe('2.0 KB/s')
  })
})

describe('fmtAgo', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it.each([
    [0, '从未'],
    [-30_000, '30 秒前'],
    [-5 * 60_000, '5 分钟前'],
    [-3 * 3_600_000, '3 小时前'],
    [-2 * 86_400_000, '2 天前'],
    [10_000, '0 秒前'],
  ])('相对现在 %d ms → %s', (offset, want) => {
    vi.useFakeTimers()
    const now = new Date('2026-12-02T12:00:00Z').getTime()
    vi.setSystemTime(now)
    expect(fmtAgo(offset === 0 ? 0 : now + offset)).toBe(want)
  })
})

describe('fmtDuration', () => {
  it.each([
    [5_000, '5s'],
    [65_000, '1m 5s'],
    [3_725_000, '1h 2m'],
    [90_000_000, '1d 1h'],
  ])('%d ms → %s', (ms, want) => {
    expect(fmtDuration(ms)).toBe(want)
  })
})

describe('fmtTime', () => {
  it('按本地时间补零输出', () => {
    expect(fmtTime(new Date(2026, 0, 2, 3, 4, 5).getTime())).toBe('2026-01-02 03:04:05')
  })
})

describe('fmtInterval', () => {
  it.each([
    [86_400 * 2, '2 天'],
    [7_200, '2 小时'],
    [300, '5 分钟'],
    [45, '45 秒'],
  ])('%d 秒 → %s', (sec, want) => {
    expect(fmtInterval(sec)).toBe(want)
  })
})

describe('delayClass', () => {
  it.each([
    [undefined, 'delay-none'],
    [0, 'delay-timeout'],
    [149, 'delay-good'],
    [150, 'delay-mid'],
    [299, 'delay-mid'],
    [300, 'delay-bad'],
  ])('%s → %s', (d, want) => {
    expect(delayClass(d)).toBe(want)
  })
})

describe('probeSummary', () => {
  it('按地区计数，常见地区在前，未知排最后；没有结果时为空', () => {
    expect(probeSummary([{ region: '日本' }, { region: '未知' }, { region: '香港' }, { region: '日本' }, { region: '香港' }, { region: '香港' }])).toBe('香港 3、日本 2、未知 1')
    expect(probeSummary([{ region: 'ZZ' }, { region: '美国' }, { region: '阿根廷' }, { region: '阿根廷' }])).toBe('美国 1、阿根廷 2、ZZ 1')
    expect(probeSummary([])).toBe('')
  })
})

describe('fmtSpan', () => {
  it.each([
    [-5000, '0 秒'],
    [12_000, '12 秒'],
    [59_000, '59 秒'],
    [180_000, '3 分钟'],
    [7500_000, '2 小时 5 分钟'],
    [7200_000, '2 小时'],
    [97_200_000, '1 天 3 小时'],
  ])('%d 毫秒 → %s', (ms, want) => {
    expect(fmtSpan(ms)).toBe(want)
  })
})

describe('kernelAlert', () => {
  const now = 1_000_000_000
  const base = { running: false, since: now - 12_000, controlled: true }

  it('内核正常时没有告警', () => {
    expect(kernelAlert({ running: true, since: now, controlled: false })).toBeNull()
  })

  it('读不到内核服务的状态：说连不上内核，可能没有运行或还在启动，可以在这里重启', () => {
    expect(kernelAlert(base, now)).toEqual({
      title: '连不上内核',
      detail: '管理服务连不上内核 API（已持续 12 秒）。内核可能没有运行，或者还在启动；在这里重启可以恢复，重启时所有连接会断开。',
      restartable: true,
    })
  })

  it('没有监管内核的服务：不能重启，提示在服务器上重启', () => {
    expect(kernelAlert({ ...base, controlled: false }, now)).toEqual({
      title: '连不上内核',
      detail: '管理服务连不上内核 API（已持续 12 秒），这个环境没有监管内核的服务。请在服务器上重启内核。',
      restartable: false,
    })
  })

  it('进程在运行但连不上 API：提示重启', () => {
    const a = kernelAlert({ ...base, service: { activeState: 'active', subState: 'running', restarts: 0 } }, now)
    expect(a?.title).toBe('内核没有响应')
    expect(a?.restartable).toBe(true)
    expect(a?.detail).toContain('内核进程在运行')
  })

  it('服务正在启动：不用重启', () => {
    const a = kernelAlert({ ...base, service: { activeState: 'activating', subState: 'auto-restart', restarts: 1 } }, now)
    expect(a).toEqual({ title: '内核正在启动', detail: '内核服务正在启动（已持续 12 秒），稍等片刻会恢复。', restartable: false })
  })

  it('服务已经失败：给出状态、被拉起的次数和查日志的办法', () => {
    const a = kernelAlert({ ...base, service: { activeState: 'failed', subState: 'failed', restarts: 5 } }, now)
    expect(a).toEqual({
      title: '内核没有运行',
      detail: '内核服务的状态是 failed，已被自动拉起 5 次（已持续 12 秒）。查看内核日志找原因（native：journalctl -u junction-kernel；docker：docker logs 容器名），或重启内核。',
      restartable: true,
    })
    expect(kernelAlert({ ...base, service: { activeState: 'inactive', subState: 'dead', restarts: 0 } }, now)?.detail).toBe(
      '内核服务的状态是 inactive（已持续 12 秒）。查看内核日志找原因（native：journalctl -u junction-kernel；docker：docker logs 容器名），或重启内核。',
    )
  })
})

describe('内核版本卡片', () => {
  it('摘要：运行中的版本和已安装的版本，标出当前', () => {
    expect(
      kernelVersionsSummary({ running: 'v1.19.34', installed: [{ version: 'v1.19.34', current: true, size: 1, modTime: '' }, { version: 'v1.19.33', current: false, size: 1, modTime: '' }] }),
    ).toBe('正在运行 v1.19.34 · 已安装 v1.19.34（当前）、v1.19.33')
    expect(kernelVersionsSummary({ running: '', installed: [] })).toBe('正在运行 — · 已安装 还没有安装的版本')
  })

  it('最新稳定版：只看比运行中的版本新的，预发布版不算', () => {
    const v = (tag: string, newer: boolean, prerelease = false) => ({ tag, newer, prerelease, publishedAt: '', notes: '', installed: false, installable: true })
    expect(newestKernelVersion({ available: [v('v1.19.99-alpha.1', true, true), v('v1.19.99', true), v('v1.19.34', false)] })).toBe('v1.19.99')
    expect(newestKernelVersion({ available: [v('v1.19.34', false), v('v1.19.33', false)] })).toBe('')
  })
})

describe('releaseNotesText', () => {
  it('把发布说明的 Markdown 整理成纯文本', () => {
    expect(
      releaseNotesText(
        '## 新功能\n\n\n- **修复**了一些问题\n* 去掉 `bug`\n![img](https://x/a.png)\n[对比](https://github.com/a/compare/b) 完成\n### 细节\n1. 第一条',
      ),
    ).toBe('新功能\n\n• 修复了一些问题\n• 去掉 `bug`\n\n对比（https://github.com/a/compare/b） 完成\n细节\n1. 第一条')
  })

  it('空说明原样返回', () => {
    expect(releaseNotesText('')).toBe('')
  })
})

describe('内核在线更新', () => {
  it('版本列表上的操作：没装的更新到，装过的切回，正在用的和装不了的没有操作', () => {
    const v = (tag: string, installed: boolean, installable = true) => ({ tag, installed, installable })
    expect(kernelVersionAction(v('v1.19.99', false), 'v1.19.34')).toBe('update')
    expect(kernelVersionAction(v('v1.19.33', true), 'v1.19.34')).toBe('switch')
    expect(kernelVersionAction(v('v1.19.34', true), 'v1.19.34')).toBe('')
    expect(kernelVersionAction(v('v1.19.0', false, false), 'v1.19.34')).toBe('')
  })

  it('进度：开始的步骤追加一行，结束时更新最近一行同名的步骤；失败带上原因', () => {
    const events: KernelUpdateEvent[] = [
      { step: 'update', done: false, detail: '下载并安装 v1.19.99' },
      { step: 'update', done: true },
      { step: 'restart', done: false },
      { step: 'restart', done: true },
      { step: 'health', done: false, detail: '等内核恢复' },
      { step: 'health', done: true, failed: true, detail: '内核报的版本是 v1.19.34，不是 v1.19.99' },
      { step: 'rollback', done: false, detail: '切回 v1.19.34' },
      { step: 'restart', done: false },
      { step: 'restart', done: true },
      { step: 'health', done: false },
      { step: 'health', done: true },
      { step: 'rollback', done: true, detail: '已切回 v1.19.34' },
    ]
    const list = events.reduce<KernelUpdateStepItem[]>(mergeKernelUpdateEvent, [])
    expect(list.map((x) => `${x.step}:${x.status}`)).toEqual([
      'update:done',
      'restart:done',
      'health:failed',
      'rollback:done',
      'restart:done',
      'health:done',
    ])
    expect(list[0].detail).toBe('下载并安装 v1.19.99')
    expect(list[2].detail).toBe('内核报的版本是 v1.19.34，不是 v1.19.99')
    expect(list[3].detail).toBe('已切回 v1.19.34')
  })

  it('没开始过的步骤结束了就忽略；结果到了以后，还在进行的步骤按成败收尾', () => {
    expect(mergeKernelUpdateEvent([], { step: 'health', done: true })).toEqual([])
    const running: KernelUpdateStepItem[] = [{ step: 'update', status: 'running', detail: '' }]
    expect(finishKernelUpdateSteps(running, false)[0].status).toBe('failed')
    expect(finishKernelUpdateSteps(running, true)[0].status).toBe('done')
  })
})

describe('kernelUpdateSummary', () => {
  const o = (result: 'updated' | 'installed' | 'rolled_back' | 'failed', step?: string, from = 'v1.19.34') => ({ ok: result === 'updated', result, from, to: 'v1.19.99', step })
  it.each([
    [o('updated'), 'success', '已切换到 v1.19.99，内核运行正常'],
    [o('installed'), 'info', '已安装 v1.19.99'],
    [o('rolled_back'), 'warning', 'v1.19.99 启动后不正常，已自动切回 v1.19.34'],
    [o('failed', 'check'), 'error', 'v1.19.99 校验当前配置没有通过，内核没有改动，仍在用 v1.19.34'],
    [o('failed', 'download'), 'error', '下载 v1.19.99 失败，内核没有改动，仍在用 v1.19.34'],
    [o('failed', 'release'), 'error', '取不到 v1.19.99 的发布信息，内核没有改动，仍在用 v1.19.34'],
    [o('failed', undefined, ''), 'error', '更新没有完成'],
  ])('%#', (outcome, type, title) => {
    const s = kernelUpdateSummary(outcome)
    expect(s.type).toBe(type)
    expect(s.title).toBe(title)
  })

  it('失败都给出处理办法', () => {
    for (const step of ['check', 'download', 'release', 'switch']) expect(kernelUpdateSummary(o('failed', step)).hint).not.toBe('')
  })
})

describe('updateCheckText', () => {
  afterEach(() => vi.useRealTimers())
  it('说明什么时候检查的、结果如何', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-12-03T10:00:00Z'))
    const t = Date.parse('2026-12-03T09:58:00Z')
    expect(updateCheckText({})).toBe('还没有检查过')
    expect(updateCheckText({ checkedAt: t, latest: 'v1.19.35' })).toBe('2 分钟前检查：有新稳定版 v1.19.35')
    expect(updateCheckText({ checkedAt: t })).toBe('2 分钟前检查：已是最新的稳定版')
    expect(updateCheckText({ checkedAt: t, checkError: '连不上 GitHub' })).toBe('2 分钟前检查失败：连不上 GitHub（一小时后重试）')
  })
})

describe('autoRestartText', () => {
  it('说明什么时候、无响应多久后重启的，失败时带上原因', () => {
    const at = new Date(2026, 11, 3, 9, 30, 5).getTime()
    expect(autoRestartText({ at, downMs: 75_000, ok: true })).toBe('2026-12-03 09:30:05，内核无响应 1 分钟后自动重启')
    expect(autoRestartText({ at, downMs: 20_000, ok: false, message: '重启失败：单元启动失败' })).toBe('2026-12-03 09:30:05，内核无响应 20 秒后自动重启，但重启失败：单元启动失败')
  })
})
