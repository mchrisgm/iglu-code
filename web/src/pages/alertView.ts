import type { components } from '../api/schema'

export type Severity = components['schemas']['AlertSeverity']
export type AlertCounts = components['schemas']['AlertCounts']

/** Severities, worst first. */
export const severities: Severity[] = ['critical', 'high', 'medium', 'low']
export const severityNames: Record<Severity, string> = { critical: 'Critical', high: 'High', medium: 'Medium', low: 'Low' }
export const severityTone: Record<Severity, 'danger' | 'info' | 'neutral'> = { critical: 'danger', high: 'danger', medium: 'info', low: 'neutral' }

/** How many alerts of each severity there are: "1 critical, 2 high". */
export const countsText = (counts: AlertCounts) =>
  severities
    .filter((s) => counts[s] > 0)
    .map((s) => `${counts[s]} ${severityNames[s].toLowerCase()}`)
    .join(', ') || 'None'
