// Dates and times in the firm's display time zone (spec §29 Design).

let zone: string | undefined // the browser's own until /api/me says otherwise

export function setZone(name: string | undefined) {
  try {
    zone = name && new Intl.DateTimeFormat(undefined, { timeZone: name }).resolvedOptions().timeZone
  } catch {
    zone = 'UTC' // as the setting says of an unknown name
  }
}

export const timeZone = () => zone

/** An Intl.DateTimeFormat that reads the zone when it formats, not when it is made. */
export function dateFormat(options: Intl.DateTimeFormatOptions, locale?: string) {
  let made: { zone: string | undefined; format: Intl.DateTimeFormat } | undefined
  const format = (d: Date | number | string) => {
    if (!made || made.zone !== zone) made = { zone, format: new Intl.DateTimeFormat(locale, { timeZone: zone, ...options }) }
    return made.format.format(new Date(d))
  }
  return Object.assign(format, { format })
}

/** "in 3 hours" or "2 days ago" for a time within a week of now; nothing further off. */
export function relativeText(at: string | Date, now = new Date(), locale?: string): string | undefined {
  const seconds = (new Date(at).getTime() - now.getTime()) / 1000
  const words = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' })
  const size = Math.abs(seconds)
  if (size < 60) return words.format(0, 'second')
  if (size < 3600) return words.format(Math.trunc(seconds / 60), 'minute')
  if (size < 86_400) return words.format(Math.trunc(seconds / 3600), 'hour')
  if (size < 7 * 86_400) return words.format(Math.trunc(seconds / 86_400), 'day')
  return undefined
}

/** A moment as the firm's clock reads it, "2027-01-31T23:59:59": what a date or time field holds. */
export function wallTime(at: Date | string): string {
  const parts = new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' })
  const p = Object.fromEntries(parts.formatToParts(new Date(at)).map((x) => [x.type, x.value]))
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}:${p.second}`
}

/** The moment a date and time field names on the firm's clock, or undefined when it holds none. */
export function fromWall(typed: string): string | undefined {
  const wall = Date.parse(`${typed}Z`)
  if (Number.isNaN(wall)) return undefined
  const offset = (t: number) => Date.parse(`${wallTime(new Date(t))}Z`) - t
  // Twice, so a day on which the clocks change is right on both sides of it.
  return new Date(wall - offset(wall - offset(wall))).toISOString()
}

/** The day of a moment on the firm's calendar, as a date field holds it; '' for none. */
export const dayOf = (at?: Date | string | null) => (at ? wallTime(at).slice(0, 10) : '')

/** The last second of a day on the firm's calendar: what ends on a day lasts all that day. */
export const endOfDay = (day: string) => fromWall(`${day}T23:59:59`)

const calendar = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeZone: 'UTC' })

/** A calendar day with no time of its own, "2027-01-31", in words: the same day in every zone. */
export const dayText = (day: string) => calendar.format(new Date(`${day.slice(0, 10)}T00:00:00Z`))
