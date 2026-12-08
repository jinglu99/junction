import { createApp } from 'vue'
import ElementPlus from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/dist/index.css'
import 'element-plus/theme-chalk/dark/css-vars.css'
import './styles.css'
import App from './App.vue'
import { router } from './router'
import { takeDesktopSession } from './api/http'

if (takeDesktopSession(location.search)) history.replaceState(null, '', location.pathname + location.hash)

createApp(App).use(ElementPlus, { locale: zhCn }).use(router).mount('#app')
