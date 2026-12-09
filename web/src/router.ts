import { createRouter, createWebHashHistory } from 'vue-router'
import { isDesktop, isLoggedIn } from './api/server'
import { DESKTOP_HIDDEN } from './pages'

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
  if (isDesktop() && DESKTOP_HIDDEN.includes(to.path)) return { path: '/rules' }
})
