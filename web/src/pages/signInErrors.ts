/**
 * What the sign-in page says for the `error` code in its address. The text is
 * fixed here and chosen by code, so nothing from the address is ever displayed.
 */
export function signInErrorMessage(code: string | null): string | undefined {
  if (code === null || code === '') return undefined
  if (code === 'policy') return 'Your device or sign-in doesn’t meet the firm’s access policy. Contact IT.'
  if (code === 'access_denied') return 'Your account doesn’t have access to Iglu. Contact IT if you need it.'
  return 'Sign-in didn’t complete. Try again.'
}

/**
 * Microsoft's correlation ID for a policy refusal, for IT to look up. It comes
 * from the address, so it is shown only if it has exactly that shape.
 */
export function policyReference(ref: string | null): string | undefined {
  return ref !== null && /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(ref) ? ref : undefined
}
