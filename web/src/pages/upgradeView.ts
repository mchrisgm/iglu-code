import type { components } from '../api/schema'

export type UpgradeStatus = components['schemas']['UpgradeStatus']
export type UpgradeTemplate = components['schemas']['UpgradeTemplate']
export type ServerUpgrade = components['schemas']['ServerUpgrade']
export type AgentRollouts = components['schemas']['AgentRollouts']
export type AgentRollout = components['schemas']['AgentRollout']
export type FeatureFlag = components['schemas']['FeatureFlag']

/** How an upgrade of a server ended (spec §15.4). */
export const upgradeState = {
  preparing: { label: 'Preparing', tone: 'info' },
  called_off: { label: 'Called off', tone: 'neutral' },
  running: { label: 'Under way', tone: 'info' },
  done: { label: 'Done', tone: 'neutral' },
  failed: { label: 'Failed', tone: 'danger' },
  rolled_back: { label: 'Went back', tone: 'danger' },
} as const

/** Where an agent rollout stands. */
export function agentRolloutState(r: Pick<AgentRollout, 'paused_reason' | 'completed_at' | 'stage' | 'waiting'>): { label: string; tone: 'info' | 'danger' | 'neutral' } {
  if (r.completed_at) return { label: 'Replaced', tone: 'neutral' }
  if (r.paused_reason) return { label: 'Paused', tone: 'danger' }
  return r.stage === 100 && r.waiting === 0 ? { label: 'Reached all', tone: 'info' } : { label: 'Rolling out', tone: 'info' }
}

export const agentStage = (stage: AgentRollout['stage']) => (stage === 100 ? 'All running igloos' : `${stage}% of the running igloos`)

/** Whether the agent that came with Iglu can still be rolled out: it came with one, and that one was not started yet. */
export const canStart = (a: Pick<AgentRollouts, 'version' | 'rollouts'>) => a.version !== '' && !a.rollouts.some((r) => r.version === a.version)

/** "base 2026.12.1: agent v1.4.0", or that its build did not say. */
export const templateAgent = (t: UpgradeTemplate) => `${t.id} ${t.version}: ${t.agent ? `agent ${t.agent}` : 'agent not recorded'}`

/** What a migration does to going back: the oldest release that still works after it. */
export const migrationText = (needs: string) => (needs ? `Takes something away: ${needs} is then the oldest release you can go back to` : 'Only adds, so you can go back')
