import type { components } from '../api/schema'
import { jumpTime } from './liveLogs'

export type StatusState = components['schemas']['StatusState']
export type StatusIncidentDraft = components['schemas']['StatusIncidentDraft']

/** Each state as the badge the app uses (Working is info, as on System status) and the word the status page uses. */
export const states: Record<StatusState, { word: string; tone: 'neutral' | 'running' | 'danger' | 'info' }> = {
  operational: { word: 'Working', tone: 'info' },
  degraded: { word: 'Degraded', tone: 'running' },
  outage: { word: 'Down', tone: 'danger' },
  maintenance: { word: 'Maintenance', tone: 'neutral' },
}

/** A new post as the admin typed it. Times are datetime-local values. */
export type PostDraft = {
  kind: 'incident' | 'maintenance'
  title: string
  body: string
  components: string[]
  impact: 'degraded' | 'outage'
  start: string
  end: string
}

export const emptyPost: PostDraft = {
  kind: 'incident',
  title: '',
  body: '',
  components: [],
  impact: 'degraded',
  start: '',
  end: '',
}

/** The request for a draft: an incident leaves out its impact only for maintenance, and empty times are left for the server's defaults. */
export function postRequest(d: PostDraft): StatusIncidentDraft {
  const out: StatusIncidentDraft = {
    kind: d.kind,
    title: d.title.trim(),
    body: d.body,
    components: d.components,
  }
  if (d.kind === 'incident') out.impact = d.impact
  const start = jumpTime(d.start)
  const end = jumpTime(d.end)
  if (start) out.starts_at = start
  if (end) out.ends_at = end
  return out
}
