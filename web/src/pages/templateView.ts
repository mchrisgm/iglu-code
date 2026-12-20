import type { TemplateStatus, TemplateVersion } from '../api/client'

/** One template and its versions, newest first, as the server lists them. */
export type TemplateGroup = { id: string; name: string; description: string; flavour: string; versions: TemplateVersion[] }

/** Groups the versions by template; the newest version names the group. */
export function byTemplate(versions: TemplateVersion[]): TemplateGroup[] {
  const groups = new Map<string, TemplateGroup>()
  for (const v of versions) {
    const group = groups.get(v.id)
    if (group) group.versions.push(v)
    else groups.set(v.id, { id: v.id, name: v.name, description: v.description, flavour: v.flavour, versions: [v] })
  }
  return [...groups.values()]
}

export const statusLabel: Record<TemplateStatus, string> = { current: 'Current', deprecated: 'Deprecated', blocked: 'Blocked' }
export const statusTone = { current: 'info', deprecated: 'neutral', blocked: 'danger' } as const satisfies Record<TemplateStatus, string>

const worstFirst = ['critical', 'high', 'medium', 'low', 'unknown'] as const

/** The scan's counts, worst first and without zeros, such as "2 critical (2 fixable), 5 high". */
export function findings(v: TemplateVersion): string {
  const scan = v.vulnerabilities
  if (!scan) return 'Not scanned yet'
  const parts = worstFirst.flatMap((s) => {
    const n = scan.counts[s]
    if (!n) return []
    const fixable = scan.fixable[s]
    return [`${n} ${s}${fixable ? ` (${fixable} fixable)` : ''}`]
  })
  return parts.length ? parts.join(', ') : 'No known vulnerabilities'
}

/** Whether the scan found anything critical or high: the version needs a look. */
export const serious = (v: TemplateVersion) => !!v.vulnerabilities && v.vulnerabilities.counts.critical + v.vulnerabilities.counts.high > 0

/** The status changes an admin can make: every status but the one it has. */
export const changesFrom = (status: TemplateStatus): TemplateStatus[] => (['current', 'deprecated', 'blocked'] as const).filter((s) => s !== status)
