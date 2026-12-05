import { createRouter, createWebHashHistory } from 'vue-router'
import { isLoggedIn } from './api/server'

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

export const RUNTIME_PAGES = [
  { path: '/overview', title: '概览', icon: 'Odometer' },
  { path: '/proxies', title: '代理', icon: 'Promotion' },
  { path: '/connections', title: '连接', icon: 'Connection' },
  { path: '/runtime-rules', title: '运行规则', icon: 'Tickets' },
  { path: '/logs', title: '日志', icon: 'Memo' },
  { path: '/settings', title: '设置', icon: 'Setting' },
]

export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/login', component: () => import('./views/Login.vue'), meta: { public: true } },
    {
      path: '/',
      component: () => import('./components/AppLayout.vue'),
      redirect: '/rules',
      children: [
        { path: 'rules', component: () => import('./views/Rules.vue'), meta: { title: '规则', config: true } },
        { path: 'groups', component: () => import('./views/Groups.vue'), meta: { title: '分组', config: true } },
        { path: 'subscriptions', component: () => import('./views/Subscriptions.vue'), meta: { title: '订阅', config: true } },
        { path: 'rulesets', component: () => import('./views/RuleSets.vue'), meta: { title: '规则集', config: true } },
        { path: 'inbounds', component: () => import('./views/Inbounds.vue'), meta: { title: '入站', config: true } },
        { path: 'exports', component: () => import('./views/Exports.vue'), meta: { title: '导出', config: true } },
        { path: 'history', component: () => import('./views/History.vue'), meta: { title: '历史', config: true } },
        { path: 'advanced', component: () => import('./views/Advanced.vue'), meta: { title: '高级', config: true } },
        { path: 'overview', component: () => import('./views/Overview.vue'), meta: { title: '概览' } },
        { path: 'proxies', component: () => import('./views/Proxies.vue'), meta: { title: '代理' } },
        { path: 'connections', component: () => import('./views/Connections.vue'), meta: { title: '连接' } },
        { path: 'runtime-rules', component: () => import('./views/RuntimeRules.vue'), meta: { title: '运行规则' } },
        { path: 'logs', component: () => import('./views/Logs.vue'), meta: { title: '日志' } },
        { path: 'settings', component: () => import('./views/Settings.vue'), meta: { title: '设置' } },
      ],
    },
  ],
})

router.beforeEach((to) => {
  if (!to.meta.public && !isLoggedIn()) return { path: '/login', query: { redirect: to.fullPath } }
})
