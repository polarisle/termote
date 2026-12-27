import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 开发时 vite 占 5173，/api 与 /ws 代理到 Go 服务。
export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:7746',
      '/ws': { target: 'http://127.0.0.1:7746', ws: true },
    },
  },
})
