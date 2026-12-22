import type { ReactNode } from 'react'
import { dateFormat, relativeText } from '../time'

const full = dateFormat({ dateStyle: 'full', timeStyle: 'long' })

/**
 * A moment: how far off it is when that is within a week ("in 3 hours"), else
 * the text given, with the date and time in full on hover (spec §29 Design).
 * `exact` keeps the text given, for log lines.
 */
export function Time({ at, exact, children }: { at: string; exact?: boolean; children: ReactNode }) {
  return (
    <time dateTime={at} title={full(at)}>
      {(!exact && relativeText(at)) || children}
    </time>
  )
}
