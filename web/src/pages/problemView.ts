import type { components } from '../api/schema'

export type ProblemReport = components['schemas']['ProblemReport']

/** Asks the header to open Report a problem, from search on any page (spec §13.5, §29.2). */
export const reportEvent = 'iglu:report-problem'

/** What a report is about: an igloo, or Iglu itself. */
export const aboutText = (r: ProblemReport) => r.igloo_name || 'Iglu'

/** Who closed a report; nobody in Iglu did when its ticket was closed, or when that account is gone. */
export const closedText = (r: ProblemReport) => (r.status !== 'closed' ? '' : r.closed_by ? `Closed by ${r.closed_by}` : r.ticket ? 'Closed with its ticket' : 'Closed')
