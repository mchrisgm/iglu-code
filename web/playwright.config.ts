import { defineConfig } from '@playwright/test'

// Runs against the real server binary in mock mode (spec §30), so the tests
// cover the embedded files, the security headers and the sign-in routes
// together. `make test` builds the binary and starts Postgres first.
const database = process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable'

export default defineConfig({
  testDir: 'e2e',
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  // "localhost", not 127.0.0.1: browsers accept Secure cookies over plain HTTP only there.
  use: { baseURL: 'http://localhost:8787' },
  webServer: {
    command: '../bin/iglu-server',
    // Trusting this machine as a reverse proxy lets each test come from its own
    // client address (e2e/helpers.ts), so the per-client rate limits stay on
    // and no test can use up another's allowance.
    env: { IGLU_MOCK: '1', IGLU_ALLOW_PATH_WORKSPACES: '1', IGLU_DATABASE_URL: database, TRUSTED_PROXY_CIDRS: '127.0.0.1/32,::1/128', REQUIRE_FOUR_EYES: 'false' },
    url: 'http://localhost:8787/readyz',
    reuseExistingServer: !process.env.CI,
  },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1280, height: 800 } } },
    { name: 'phone-360', use: { viewport: { width: 360, height: 740 } } },
  ],
})
