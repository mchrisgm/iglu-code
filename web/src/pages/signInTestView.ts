import type { SignInFindings } from '../api/client'
import { dateFormat } from '../time'

const plural = new Intl.PluralRules('en')
const when = dateFormat({ dateStyle: 'medium', timeStyle: 'medium' })

const lasts = (seconds: number): string => {
  const [n, unit] = seconds >= 86_400 ? [Math.floor(seconds / 86_400), 'day'] : [Math.max(1, Math.floor(seconds / 3600)), 'hour']
  return `${n} ${plural.select(n) === 'one' ? unit : `${unit}s`}`
}

/** What the provider sent, as name and value, in the order an admin checks it. */
export function signInFacts(f: SignInFindings): [string, string][] {
  const more = f.groups_total - f.groups.length
  const facts: [string, string | undefined][] = [
    ['Sign-in name', f.login],
    ['Permanent ID', f.subject],
    ['Email', f.email ?? 'None that the provider says is verified'],
    ['Department', f.department],
    ['Job title', f.job_title],
    ['Cost centre', f.cost_centre],
    ['Refresh token', !f.refresh_token ? 'None' : `${f.refreshed ? 'Arrived and worked' : 'Arrived but did not work'}${f.refresh_lasts_seconds ? `. Lasts ${lasts(f.refresh_lasts_seconds)}` : ''}`],
    ['Signed in at', f.authenticated_at ? when.format(new Date(f.authenticated_at)) : 'Not sent'],
    ['Groups', f.groups_total === 0 ? 'None' : `${f.groups_total}: ${f.groups.join(', ')}${more > 0 ? `, and ${more} more` : ''}`],
  ]
  return facts.filter((fact): fact is [string, string] => !!fact[1])
}

const ninetyDays = 90 * 86_400

/** What a provider that signs people in still falls short of, each with what to do. */
export function signInWarnings(f: SignInFindings): string[] {
  if (f.problem) return []
  const out: string[] = []
  if (!f.refresh_token) out.push('No refresh token came, so Iglu would not notice when somebody leaves. Allow refresh tokens for the application, or add the offline_access scope.')
  else if (!f.refreshed) out.push(`The refresh token did not work, so Iglu would not notice when somebody leaves. ${f.refresh_problem ?? ''}`.trim())
  else if (f.refresh_lasts_seconds && f.refresh_lasts_seconds < ninetyDays)
    out.push(`The refresh token lasts ${lasts(f.refresh_lasts_seconds)}. People who are away longer are suspended until they sign in again, so allow 90 days or more.`)
  if (!f.signed_in_again) out.push('The provider did not say that you signed in just now, so nobody who signs in with it could confirm a change that needs a fresh sign-in. It should send auth_time.')
  if (f.groups_cut) out.push('The provider seems to have left groups out. Have it send only the groups that Iglu uses.')
  return out
}
