import { defineConfig } from '@playwright/test'

// Runs against the real server binary in mock mode (spec §30), so the tests
// cover the embedded files, the security headers and the sign-in routes
// together. `make test` builds the binary and starts Postgres first.
const database = process.env.IGLU_TEST_DATABASE_URL ?? 'postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable'

const desktop = { viewport: { width: 1280, height: 800 } }
const phone = { viewport: { width: 360, height: 740 } }
const later = ['four-eyes.spec.ts', 'privacy.spec.ts', 'oidc.spec.ts', 'no-microsoft.spec.ts', 'home.spec.ts']

// The suite runs with change approval off (a small deployment, spec §13.1), so
// each flow saves directly. four-eyes.spec.ts turns it on, so it runs alone
// once every other test is done, and turns it off again.
// privacy.spec.ts signs in as the only privacy officers, Rita and Quinn, whom
// profile.spec.ts signs out everywhere, so it runs once those are done,
// alongside four-eyes (it changes nothing that change approval governs).
// no-microsoft.spec.ts and home.spec.ts have servers of their own: playwright.no-microsoft.config.ts, playwright.home.config.ts.
const all = [
  { name: 'pools', testMatch: 'pools.setup.ts' },
  { name: 'desktop', use: desktop, testIgnore: later, dependencies: ['pools'] },
  { name: 'phone-360', use: phone, testIgnore: later, dependencies: ['pools'] },
  { name: 'four-eyes', use: desktop, testMatch: 'four-eyes.spec.ts', dependencies: ['desktop', 'phone-360'] },
  { name: 'privacy-desktop', use: desktop, testMatch: 'privacy.spec.ts', dependencies: ['desktop', 'phone-360'] },
  { name: 'privacy-phone-360', use: phone, testMatch: 'privacy.spec.ts', dependencies: ['desktop', 'phone-360'] },
  // oidc.spec.ts changes who may sign in with what, which every other test sees.
  { name: 'oidc', use: desktop, testMatch: 'oidc.spec.ts', dependencies: ['four-eyes', 'privacy-desktop', 'privacy-phone-360'] },
]

// CI runs each screen size in a job, with a server and a database that the other
// does not touch, and `make test` one after the other. Without IGLU_E2E_SIZE
// both share one server.
const size = process.env.IGLU_E2E_SIZE
if (size && size !== 'desktop' && size !== 'phone-360') throw new Error(`IGLU_E2E_SIZE is desktop or phone-360, not ${size}`)
const chosen = all.filter(({ name }) => !size || name === 'pools' || name.endsWith('phone-360') === (size === 'phone-360'))

export default defineConfig({
  testDir: 'e2e',
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  // "localhost", not 127.0.0.1: browsers accept Secure cookies over plain HTTP only there.
  // The app's service worker (spec §29.4) would answer some requests itself, out of
  // page.route's sight; pwa.spec.ts lets it run.
  // Screenshots for people are taken at twice the size.
  use: { baseURL: 'http://localhost:8787', serviceWorkers: 'block', deviceScaleFactor: process.env.IGLU_SCREENSHOTS === '1' ? 2 : 1 },
  webServer: {
    command: '../bin/iglu-server > ../bin/e2e-server.log', // which CI shows when a test fails
    // Trusting this machine as a reverse proxy lets each test come from its own
    // client address (e2e/helpers.ts), so the per-client rate limits stay on
    // and no test can use up another's allowance.
    env: { IGLU_MOCK: '1', IGLU_ALLOW_PATH_WORKSPACES: '1', IGLU_DATABASE_URL: database, TRUSTED_PROXY_CIDRS: '127.0.0.1/32,::1/128', REQUIRE_FOUR_EYES: 'false', DATA_ALLOWED_CIDRS: '10.20.0.0/16' },
    url: 'http://localhost:8787/readyz',
    reuseExistingServer: !process.env.CI,
    // A server that is killed counts for another 15 seconds, and the next one on its database allows each client half as much.
    gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
  },
  projects: chosen.map((p) => ({ ...p, dependencies: p.dependencies?.filter((d) => chosen.some(({ name }) => name === d)) })),
})
