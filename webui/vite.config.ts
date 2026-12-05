import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// Mirrors the production nginx proxy: the control token stays server-side and
// is attached only to requests from the WebUI's own client (X-Bosun-Request).
const bearerToken = process.env.BOSUN_BEARER_TOKEN || ''

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: {
      '/api': {
        target: process.env.BOSUN_API_URL || 'http://localhost:9090',
        changeOrigin: true,
        configure: (proxy) => {
          proxy.on('proxyReq', (proxyReq, req) => {
            if (bearerToken && req.headers['x-bosun-request'] === '1') {
              proxyReq.setHeader('Authorization', `Bearer ${bearerToken}`)
            }
          })
        },
      },
    },
  },
})
