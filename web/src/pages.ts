// 侧边栏的页面清单（与路由分开，便于单测）。
export const CONFIG_PAGES = [
  { path: '/rules', title: '规则', icon: 'List' },
  { path: '/groups', title: '分组', icon: 'Files' },
  { path: '/subscriptions', title: '订阅', icon: 'Link' },
  { path: '/rulesets', title: '规则集', icon: 'Collection' },
  { path: '/inbounds', title: '入站', icon: 'Download' },
  { path: '/exports', title: '导出', icon: 'Share' },
  { path: '/history', title: '历史', icon: 'Clock' },
  { path: '/advanced', title: '高级', icon: 'Document' },
]

/** 桌面版只给本机用，没有导出（和公网访问）。 */
export const DESKTOP_HIDDEN = ['/exports']

export function configPages(desktop: boolean) {
  return desktop ? CONFIG_PAGES.filter((p) => !DESKTOP_HIDDEN.includes(p.path)) : CONFIG_PAGES
}

export const RUNTIME_PAGES = [
  { path: '/overview', title: '概览', icon: 'Odometer' },
  { path: '/proxies', title: '代理', icon: 'Promotion' },
  { path: '/connections', title: '连接', icon: 'Connection' },
  { path: '/runtime-rules', title: '运行规则', icon: 'Tickets' },
  { path: '/logs', title: '日志', icon: 'Memo' },
  { path: '/settings', title: '设置', icon: 'Setting' },
]
