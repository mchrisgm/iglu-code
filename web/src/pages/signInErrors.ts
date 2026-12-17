/**
 * What the sign-in page says for the `error` code in its address. The text is
 * fixed here and chosen by code, so nothing from the address is ever displayed.
 */
export function signInErrorMessage(code: string | null): string | undefined {
  if (code === null || code === '') return undefined
  if (code === 'access_denied') return 'Your account doesn’t have access to Iglu. Contact IT if you need it.'
  return 'Sign-in didn’t complete. Try again.'
}
