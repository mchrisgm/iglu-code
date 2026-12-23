import type { components } from '../api/schema'
import { dateFormat } from '../time'
import { jumpTime } from './liveLogs'

export type StatusState = components['schemas']['StatusState']
export type StatusIncidentDraft = components['schemas']['StatusIncidentDraft']
export type StatusPage = components['schemas']['StatusPage']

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

/** The header dot's name for screen readers and its tooltip. */
export const dotLabel = (s: StatusState) => (s === 'operational' ? 'Iglu is working. Open the status page' : `Iglu status: ${states[s].word}. Open the status page`)

const clock = dateFormat({ timeStyle: 'short' }).format

/** What the header's banner says: the incidents in force (spec §19.6), newest first, in one line however many there are; without one, the maintenance in force or due within 15 minutes (§15.4). */
export function bannerText(page: StatusPage, now = Date.now()): string | undefined {
  const incidents = page.incidents.active.filter((i) => i.kind === 'incident').sort((a, b) => b.starts_at.localeCompare(a.starts_at))
  if (incidents.length === 0) {
    const planned = [...page.incidents.active, ...page.incidents.upcoming]
      .filter((i) => i.kind === 'maintenance' && Date.parse(i.starts_at) <= now + 15 * 60_000)
      .sort((a, b) => a.starts_at.localeCompare(b.starts_at))[0]
    if (!planned) return undefined
    const starts = new Date(planned.starts_at)
    return starts.getTime() > now ? `Maintenance at ${clock(starts)}: ${planned.title}` : `Maintenance: ${planned.title}`
  }
  const more = incidents.length - 1
  return more === 0 ? incidents[0].title : `${incidents[0].title}, and ${more} more ${more === 1 ? 'incident' : 'incidents'}`
}
