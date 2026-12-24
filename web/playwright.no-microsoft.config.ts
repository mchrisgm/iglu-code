import { defineConfig } from '@playwright/test'
import base from './playwright.config'

// The firm without Microsoft of `make demo-oidc` (extension spec §41.1), on a
// database of its own beside the test database. Iglu always listens on port
// 8787, so this runs after the rest.
const database = new URL(process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable')
database.pathname += '_no_microsoft'

export default defineConfig({
  ...base,
  webServer: {
    command: '../bin/iglu-server',
    env: {
      IGLU_MOCK: '1',
      IGLU_DEMO: 'oidc',
      COMPANY_PROVIDER: 'oidc',
      LOGIN_PROVIDERS: 'oidc,github',
      OIDC_NAME: 'Firm ID',
      IGLU_ALLOW_PATH_WORKSPACES: '1',
      IGLU_DATABASE_URL: database.href,
      TRUSTED_PROXY_CIDRS: '127.0.0.1/32,::1/128',
      REQUIRE_FOUR_EYES: 'false',
      DATA_ALLOWED_CIDRS: '10.20.0.0/16',
    },
    url: 'http://localhost:8787/readyz',
    reuseExistingServer: false,
  },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1280, height: 800 } }, testMatch: 'no-microsoft.spec.ts' },
    { name: 'phone-360', use: { viewport: { width: 360, height: 740 } }, testMatch: 'no-microsoft.spec.ts' },
  ],
})
