import { createHash } from 'node:crypto'
import { readdirSync, readFileSync } from 'node:fs'
import react from '@vitejs/plugin-react'
import type { Plugin } from 'vite'
import { defineConfig } from 'vitest/config'

/**
 * Writes sw.js (spec §29.4): the worker in sw/worker.js, told which built
 * files make the app shell and a version that changes with any of them, so a
 * release installs a new worker and the page offers to reload.
 */
function serviceWorker(): Plugin {
  return {
    name: 'iglu-service-worker',
    apply: 'build',
    // After Vite's own plugins, which drop the script of a chunk that is only
    // styles: one missing file stops the whole worker from installing.
    enforce: 'post',
    generateBundle(_, bundle) {
      const built = Object.keys(bundle).filter((name) => /\.(js|css|woff2?|svg|png)$/.test(name))
      const fromPublic = ['offline.html', 'offline.css', ...readdirSync('public/icons').map((name) => `icons/${name}`)]
      const shell = [...built, ...fromPublic].map((name) => `/${name}`).sort()
      const version = createHash('sha256')
      for (const name of fromPublic) version.update(readFileSync(`public/${name}`))
      version.update(shell.join('\n'))
      const head = `const VERSION = ${JSON.stringify(version.digest('hex').slice(0, 16))}\nconst SHELL = ${JSON.stringify(shell)}\n`
      this.emitFile({ type: 'asset', fileName: 'sw.js', source: head + readFileSync('sw/worker.js', 'utf8') })
    },
  }
}

export default defineConfig({
  plugins: [react(), serviceWorker()],
  // The server binary embeds the build from here (internal/webui).
  // `npm run dev` serves the pages; the API comes from a server started with `make demo`.
  server: { proxy: { '/api': 'http://localhost:8787', '/auth': 'http://localhost:8787' } },
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    // Small modules that several pages share travel in one file. Each on its own
    // made some pages ask for 30 files, and every file counts towards the
    // 300 requests a minute that one address may make (spec §31).
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: 'app', tags: ['$initial'], priority: 1 },
            { name: 'shared', minShareCount: 2, maxModuleSize: 8_000 },
          ],
        },
      },
    },
  },
  test: { include: ['src/**/*.test.{ts,tsx}'] },
})
