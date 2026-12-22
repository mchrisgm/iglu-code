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
