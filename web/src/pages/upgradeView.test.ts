import { describe, expect, it } from 'vitest'
import { agentRolloutState, agentStage, canStart, migrationText, templateAgent, type AgentRollout } from './upgradeView'

describe('agent rollouts', () => {
  const r = { stage: 25, waiting: 0, paused_reason: '' } as AgentRollout
  it('says where a rollout stands', () => {
    expect(agentRolloutState(r).label).toBe('Rolling out')
    expect(agentRolloutState({ ...r, stage: 100, waiting: 2 }).label).toBe('Rolling out')
    expect(agentRolloutState({ ...r, stage: 100 }).label).toBe('Reached all')
    expect(agentRolloutState({ ...r, paused_reason: 'x' })).toEqual({ label: 'Paused', tone: 'danger' })
    expect(agentRolloutState({ ...r, paused_reason: 'x', completed_at: '2030-01-01T00:00:00Z' }).label).toBe('Replaced')
    expect(agentStage(5)).toBe('5% of the running igloos')
  })
  it('starts only an agent that came with Iglu and has no rollout yet', () => {
    expect(canStart({ version: '', rollouts: [] })).toBe(false)
    expect(canStart({ version: 'v1.5.0', rollouts: [{ ...r, version: 'v1.4.0' }] })).toBe(true)
    expect(canStart({ version: 'v1.5.0', rollouts: [{ ...r, version: 'v1.5.0' }] })).toBe(false)
  })
})

describe('the next release', () => {
  it('says what a migration means for going back', () => {
    expect(migrationText('')).toContain('you can go back')
    expect(migrationText('v1.4.0')).toContain('v1.4.0 is then the oldest release')
  })
  it('names the agent of a template, or that none was recorded', () => {
    expect(templateAgent({ id: 'base', version: '2026.12.1', agent: 'v1.4.0' })).toBe('base 2026.12.1: agent v1.4.0')
    expect(templateAgent({ id: 'base', version: '1', agent: '' })).toBe('base 1: agent not recorded')
  })
})
