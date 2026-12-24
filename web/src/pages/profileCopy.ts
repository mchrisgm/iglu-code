import type { HeldWay, Me, ProviderID } from '../api/client'

const plural = new Intl.PluralRules('en')

/** What the page says after "Sign out other sessions" ended `n` of them. */
export function endedMessage(n: number): string {
  if (n === 0) return 'No other sessions were signed in.'
  return plural.select(n) === 'one' ? '1 other session signed out.' : `${n} other sessions signed out.`
}

/** What people call each sign-in provider. The firm names its own (identity.oidc_name); the Shell sets it here. */
export const providerName: Record<ProviderID, string> = { microsoft: 'Microsoft', github: 'GitHub', oidc: 'Company account' }

/** The company sign-in, by the name people here know it by. */
export const companyName = (me: Pick<Me, 'company_provider' | 'oidc_name'>): string => (me.company_provider === 'oidc' ? me.oidc_name : providerName[me.company_provider])

/** Why someone would link each provider (spec §4: gaps are explained, not hidden). */
export const linkReason: Record<ProviderID, string> = {
  microsoft: 'Link Microsoft to browse Azure DevOps.',
  github: 'Link GitHub to browse GitHub repositories.',
  oidc: 'Link it to sign in with it too.',
}

const linkErrors: Record<string, string> = {
  taken: 'That account already belongs to someone else in Iglu, so it wasn’t linked. Contact IT if it’s yours.',
  already: 'You already have an account from that provider linked. Unlink it first to link a different one. Only an admin can unlink a Microsoft account.',
  denied: 'That account doesn’t have access to Iglu, so it wasn’t linked. Contact IT if you need it.',
  down: 'Iglu can’t reach that provider, so nothing was linked. Try again in a few minutes.',
}

const isProvider = (value: string | null): value is ProviderID => value !== null && Object.hasOwn(providerName, value)

/**
 * What the Profile page says for the result code in its address after linking
 * or unlinking. The words are fixed here and chosen by code, so nothing from
 * the address is ever displayed.
 */
export function profileNotice(params: URLSearchParams): { tone: 'ok' | 'error'; text: string } | undefined {
  const linked = params.get('linked')
  const unlinked = params.get('unlinked')
  const error = params.get('link_error')
  if (isProvider(linked)) return { tone: 'ok', text: `${providerName[linked]} linked. You can sign in with either account.` }
  if (isProvider(unlinked)) return { tone: 'ok', text: `${providerName[unlinked]} unlinked.` }
  if (error !== null) return { tone: 'error', text: (Object.hasOwn(linkErrors, error) && linkErrors[error]) || 'Linking didn’t complete. Try again.' }
  return undefined
}

const pushErrors: Record<string, string> = {
  other_account: 'You consented with a different Microsoft account, so pushing wasn’t allowed. Use the account you sign in to Iglu with.',
  not_allowed: 'Your policies don’t let you push to Azure DevOps, so pushing wasn’t allowed.',
  denied: 'Consent was not given at Microsoft, so pushing wasn’t allowed.',
}

/** The result of allowing or stopping pushes to Azure DevOps, as fixed words. */
export function pushNotice(params: URLSearchParams): { tone: 'ok' | 'error'; text: string } | undefined {
  if (params.get('push_linked') === '1') return { tone: 'ok', text: 'Igloos can now push to Azure DevOps as you.' }
  if (params.get('push_unlinked') === '1') return { tone: 'ok', text: 'Igloos can no longer push to Azure DevOps as you. They can still clone and fetch.' }
  const error = params.get('push_error')
  if (error !== null) return { tone: 'error', text: (Object.hasOwn(pushErrors, error) && pushErrors[error]) || 'Allowing pushes didn’t complete. Try again.' }
  return undefined
}

/** Whether the page was loaded again after "I just activated a role" checked the groups. */
export const groupsRefreshed = (params: URLSearchParams): boolean => params.get('groups') === 'refreshed'

export const hours = (n: number): string => (plural.select(n) === 'one' ? '1 hour' : `${n} hours`)

/** Whether the page was loaded again after an eligible role was activated. */
export const roleActivated = (params: URLSearchParams): boolean => params.get('role') === 'activated'

/** An activation being asked for; kept across a sign-in for step-up. */
export type Activation = { assignmentId: string; reason: string; hours: number }

export const isActivation = (value: unknown): value is Activation => {
  const a = value as Partial<Activation> | null
  return typeof a?.assignmentId === 'string' && typeof a.reason === 'string' && typeof a.hours === 'number'
}

/** Who the role behind a permission was given to (spec §4.1, "Explanations"). */
export function givenTo(way: HeldWay): string {
  const group = way.principal_name ?? way.principal_id
  if (way.principal_type === 'entra_group') return `Given to Entra group ${group}`
  if (way.principal_type === 'oidc_group') return `Given to OpenID Connect group ${group}`
  if (way.principal_type === 'iglu_group') return `Given to group ${group}`
  return way.principal_type === 'emergency_list' ? 'From the emergency admin list' : 'Given to you'
}

/** The roles the permission comes down from, when it is not the given role's own. */
export const inheritedFrom = (way: HeldWay): string[] => way.from.filter((name) => name !== way.role)

export const permissionCount = (n: number): string => (plural.select(n) === 'one' ? `${n} permission` : `${n} permissions`)
