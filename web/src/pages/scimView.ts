import type { ScimDirectory, ScimToken } from '../api/client'

const hex = (bytes: Uint8Array) => Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')

/**
 * A new token for the identity provider and its SHA-256, the only part that
 * leaves the browser: neither Iglu nor whoever approves it holds the token.
 */
export async function newScimToken(): Promise<{ token: string; sha256: string }> {
  const token = `iglu_scim_${hex(crypto.getRandomValues(new Uint8Array(32)))}`
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token))
  return { token, sha256: hex(new Uint8Array(digest)) }
}

/** The networks somebody typed, one to a line or with commas. */
export const networks = (typed: string): string[] => typed.split(/[\s,]+/).filter(Boolean)

const day = 86_400_000

/** How long a token is good for yet; a month before its end is the time to replace it (extension spec §36.2). */
export function tokenState(t: ScimToken, now: Date): { text: string; tone: 'success' | 'danger' | 'neutral' } {
  const left = Math.floor((Date.parse(t.expires_at) - now.getTime()) / day)
  if (Date.parse(t.expires_at) <= now.getTime()) return { text: 'Expired', tone: 'neutral' }
  if (left < 30) return { text: left < 1 ? 'Ends within a day' : `Ends in ${left} ${left === 1 ? 'day' : 'days'}`, tone: 'danger' }
  return { text: 'Good', tone: 'success' }
}

/** Whether another token can be made: only so many are good at one time. */
export const roomForToken = (d: ScimDirectory, now: Date): boolean => d.tokens.filter((t) => Date.parse(t.expires_at) > now.getTime()).length < d.tokens_max

/** What to do next before the provider can send anything; empty when it can. */
export function scimNext(d: ScimDirectory, now: Date): string {
  if (!d.issuer) return 'First save the issuer of the OpenID Connect provider below: the directory belongs to it.'
  if (!d.on) return 'Turn on “Take people and groups by SCIM” below. Until then the address answers nothing.'
  if (!d.tokens.some((t) => Date.parse(t.expires_at) > now.getTime())) return 'Make a token, then enter it and the address at the provider.'
  if (!d.last_request_at) return 'Nothing has arrived yet. Enter the address and the token at the provider, and have it test the connection.'
  return ''
}
