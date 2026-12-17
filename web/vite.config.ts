import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  // The server binary embeds the build from here (internal/webui).
  build: { outDir: '../internal/webui/dist', emptyOutDir: true },
  test: { include: ['src/**/*.test.{ts,tsx}'] },
})
