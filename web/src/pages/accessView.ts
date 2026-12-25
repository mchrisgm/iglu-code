import type { AccessRequest, Me, SettingDefinition } from '../api/client'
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

/** Whether to offer the requests to decide: owners of groups and holders of access_requests.decide. For showing only; the server checks each one. */
export const decidesRequests = (me: Me) => me.owns_groups || me.permissions.includes('access_requests.decide')

/** The Requests page is open to deciders, and to anyone with a data request to decide or waiting (spec §8.4). */
export const seesRequests = (me: Me) => !me.home && (decidesRequests(me) || (me.data_requests ?? 0) > 0)

/** A decision being made, kept across a step-up sign-in. */
export type Decision = { id: string; approve: boolean; note: string }

export const isDecision = (value: unknown): value is Decision => {
  const d = value as Partial<Decision> | null
  return typeof d?.id === 'string' && typeof d.approve === 'boolean' && typeof d.note === 'string'
}
