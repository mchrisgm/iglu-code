export type KeyDraft = { label: string; public_key: string; expires_in_days: string }

export const newKey: KeyDraft = { label: '', public_key: '', expires_in_days: '90' }

/** How long a key may last, from the shortest. The server holds the limit (spec §26.3: at most 365 days). */
export const lifetimes = ['30', '90', '180', '365']

/** What is wrong with a pasted key, checked before it leaves the browser: a private key never should. */
export function keyProblem(key: string): string | undefined {
  if (key.includes('PRIVATE KEY')) return 'This is a private key, and it was not sent. Paste the file that ends in .pub instead.'
  if (!key.trim()) return 'Paste the line of your .pub file.'
  return undefined
}

/** The draft kept while the person signed in again, if it is one. */
export function keptKey(kept: unknown): KeyDraft | undefined {
  if (typeof kept !== 'object' || kept === null || !('public_key' in kept)) return undefined
  const text = (name: keyof KeyDraft) => {
    const v: unknown = (kept as Record<string, unknown>)[name]
    return typeof v === 'string' ? v : newKey[name]
  }
  return { label: text('label'), public_key: text('public_key'), expires_in_days: text('expires_in_days') }
}
