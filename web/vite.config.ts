import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  // The server binary embeds the build from here (internal/webui).
  // `npm run dev` serves the pages; the API comes from a server started with `make demo`.
  server: { proxy: { '/api': 'http://localhost:8787', '/auth': 'http://localhost:8787' } },
  build: { outDir: '../internal/webui/dist', emptyOutDir: true },
  test: { include: ['src/**/*.test.{ts,tsx}'] },
})
