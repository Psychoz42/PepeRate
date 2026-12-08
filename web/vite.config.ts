import react from '@vitejs/plugin-react'
import { defineConfig, loadEnv } from 'vite'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '..', 'PEPERATE_')
  const caddy = `http://127.0.0.1:${env.PEPERATE_HTTP_PORT || '8080'}`

  return {
    base: './',
    plugins: [react()],
    server: {
      proxy: {
        '/api': caddy,
        '/public': caddy,
      },
    },
  }
})
