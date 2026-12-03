import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 开发时把接口转发到本机运行的 junction serve（地址可用 JUNCTION_API 覆盖）。
export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      '/api': process.env.JUNCTION_API ?? 'http://127.0.0.1:8080',
      '/sub': process.env.JUNCTION_API ?? 'http://127.0.0.1:8080',
      '/kernel': {
        target: process.env.JUNCTION_API ?? 'http://127.0.0.1:8080',
        ws: true,
      },
    },
  },
})
