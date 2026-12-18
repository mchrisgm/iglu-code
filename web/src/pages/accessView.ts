import type { AccessRequest, SettingDefinition } from '../api/client'
import { counted } from './SettingsEdit'

/**
 * Whether a person's value leaves a feature locked (spec §5.5): off, the
 * lowest choice, an empty list or a number of none. Where none means no
 * limit, or an empty list allows everything, it is open.
 */
export function locked(def: SettingDefinition, value: unknown): boolean {
  switch (def.type) {
    case 'bool':
      return value !== true
    case 'enum':
      return value === def.allowed?.[0]
    case 'list':
      return !def.empty_means_all && Array.isArray(value) && value.length === 0
    case 'int':
    case 'number':
      return !def.zero_is_unlimited && value === 0
    default:
      return false
  }
}

type Tone = 'running' | 'neutral' | 'info' | 'danger'

/** Where a request stands, as a badge. */
export function requestState(r: AccessRequest, now = new Date()): { tone: Tone; word: string } {
  switch (r.status) {
    case 'pending':
      return { tone: 'info', word: 'Waiting for a decision' }
    case 'approved':
      return r.grant_expires_at && new Date(r.grant_expires_at) > now ? { tone: 'running', word: 'Approved' } : { tone: 'neutral', word: 'Ended' }
    case 'denied':
      return { tone: 'danger', word: 'Denied' }
    default:
      return { tone: 'neutral', word: 'Withdrawn' }
  }
}

export const daysWords = (n: number) => counted(n, 'day', 'days')
