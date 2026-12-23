import type { components } from '../api/schema'

export type RequestTicket = components['schemas']['RequestTicket']

/** What people call each ticketing tool; Jira is Jira to them, wherever it runs. */
export const providerName: Record<components['schemas']['TicketProvider'], string> = { servicenow: 'ServiceNow', jira_cloud: 'Jira', jira_dc: 'Jira' }

/** A request's ticket in words: its name, where it opens, and how it stands (spec §13.5). */
export function ticketLines(t: RequestTicket): { name: string; url?: string; note: string } {
  const tool = providerName[t.provider]
  const note = t.decision
    ? `${t.decision === 'approved' ? 'Approved' : 'Rejected'} there${t.decided_by ? ` by ${t.decided_by}` : ''}`
    : [t.pending ? `${tool} does not have it yet. Iglu goes on trying.` : t.state && (t.decides ? `${t.state}.` : t.state), t.decides && 'It is decided there, not in Iglu.'].filter(Boolean).join(' ')
  return { name: t.number ? `${t.number} in ${tool}` : 'Ticket pending', url: t.url && /^https?:\/\//.test(t.url) ? t.url : undefined, note }
}
