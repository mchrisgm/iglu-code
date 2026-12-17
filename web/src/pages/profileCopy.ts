import type { ProviderID } from '../api/client'

const plural = new Intl.PluralRules('en')

/** What the page says after "Sign out other sessions" ended `n` of them. */
export function endedMessage(n: number): string {
  if (n === 0) return 'No other sessions were signed in.'
  return plural.select(n) === 'one' ? '1 other session signed out.' : `${n} other sessions signed out.`
}

export const providerName: Record<ProviderID, string> = { microsoft: 'Microsoft', github: 'GitHub' }
