import { defineConfig } from '@playwright/test'
import base from './playwright.config'

// Iglu at home (home spec §44 to §46). home.spec.ts starts a server for each
// test, because Iglu is set up only once, so one worker and no webServer.
// Iglu always listens on port 8787: this runs after the rest.
export default defineConfig({
  ...base,
  webServer: undefined,
  workers: 1,
  projects: [
    { name: 'desktop', use: { viewport: { width: 1280, height: 800 } }, testMatch: 'home.spec.ts' },
    { name: 'phone-360', use: { viewport: { width: 360, height: 740 } }, testMatch: 'home.spec.ts' },
  ],
})
