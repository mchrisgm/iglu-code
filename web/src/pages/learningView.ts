import type { components } from '../api/schema'

export type LearningReportRow = components['schemas']['LearningReportRow']

/** The completion report's rows as one block a group, in the order the server sends them (group name, then tutorial). */
export function reportByGroup(rows: LearningReportRow[]) {
  const out: { id: string; name: string; members: number; tutorials: LearningReportRow[] }[] = []
  for (const r of rows) {
    let g = out.at(-1)
    if (g?.id !== r.group_id) {
      g = { id: r.group_id, name: r.group_name, members: r.members, tutorials: [] }
      out.push(g)
    }
    g.tutorials.push(r)
  }
  return out
}

const plural = new Intl.PluralRules('en')
export const peopleText = (n: number) => `${n} ${plural.select(n) === 'one' ? 'person' : 'people'}`

/** One tutorial's counts in words: passed out of the group, then those part way, then the score. */
export function countsText(r: LearningReportRow) {
  const parts = [`${r.completed} of ${r.members} passed`]
  if (r.in_progress > 0) parts.push(`${r.in_progress} in progress`)
  if (r.average_score !== undefined) parts.push(`average score ${r.average_score}%`)
  return parts
}
