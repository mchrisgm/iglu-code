import type { components } from '../api/schema'

export type SetupState = components['schemas']['SetupState']
export type SetupStep = components['schemas']['SetupWizardStep']

/** "Setup: 6 of 8 done", as the Admin card says it (spec §29.3). */
export const setupWords = (s: SetupState) => `Setup: ${s.done} of ${s.total} done`

/** How a step's state reads, with the badge tone it gets. */
export const stateWords: Record<SetupStep['state'], { word: string; tone: 'done' | 'info' | 'neutral' }> = {
  done: { word: 'Done', tone: 'done' },
  skipped: { word: 'Skipped', tone: 'info' },
  todo: { word: 'To do', tone: 'neutral' },
}

/** The step to work on next: the first not done and not skipped, else the first skipped. */
export const nextStep = (s: SetupState) => s.steps.find((x) => x.state === 'todo') ?? s.steps.find((x) => x.state === 'skipped')

const opened = 'iglu.setup-opened'

/**
 * Whether to open the wizard by itself: on a fresh install (nothing recorded,
 * not finished), once per browser, so the first admin meets it.
 */
export function openOnce(s: SetupState, storage: Pick<Storage, 'getItem' | 'setItem'>): boolean {
  if (s.started || s.finished || storage.getItem(opened)) return false
  storage.setItem(opened, '1')
  return true
}

/** The demo database practice igloos read (spec §29.3), as the data sources route takes it. */
export const demoSource = {
  slug: 'demo-market-data',
  name: 'Demo market data',
  description: 'Fictional prices and trades for tutorials. Practice igloos only.',
  type: 'postgres',
  environment: 'dev',
  classification: 'public',
  config: { host: 'demo-market-data', port: 5432, database: 'market' },
  auth_modes: ['service'],
  secrets: { read: 'demo-market-data-reader' },
  tags: ['demo', 'tutorial-safe'],
  discoverable: true,
  enabled: true,
}
