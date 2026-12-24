/**
 * What the sign-in page says for the `error` code in its address. The text is
 * fixed here and chosen by code, so nothing from the address is ever displayed.
 * `company` is what the firm calls its own OpenID Connect sign-in, given when
 * the error came from there.
 */
export function signInErrorMessage(code: string | null, company?: string): string | undefined {
  if (code === null || code === '') return undefined
  if (code === 'provider_down') return `Iglu can’t reach ${company ?? 'the sign-in provider'}. Try again in a few minutes.`
  if (code === 'not_fresh') return `${company ?? 'The sign-in provider'} didn’t confirm that you signed in just now, so nothing was changed. You’re still signed in. Tell IT if it happens again.`
  if (code === 'policy') return 'Your device or sign-in doesn’t meet the firm’s access policy. Contact IT.'
  if (code === 'access_denied') return 'Your account doesn’t have access to Iglu. Contact IT if you need it.'
  return company ? `Sign-in with ${company} didn’t complete. Try again.` : 'Sign-in didn’t complete. Try again.'
}

/**
 * What IT looks the failure up by: Microsoft's correlation ID for a policy
 * refusal, or the ID of the request in Iglu's log. It comes from the address,
 * so it is shown only if it has exactly one of those shapes.
 */
export function signInReference(ref: string | null): string | undefined {
  return ref !== null && /^([0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}|[0-9a-f]{32})$/i.test(ref) ? ref : undefined
}
