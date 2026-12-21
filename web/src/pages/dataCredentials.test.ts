import { describe, expect, it } from 'vitest'
import { credentialText } from './DataCredentials'

describe('credentialText', () => {
  it('says whose sign-in Iglu keeps, and for how long', () => {
    expect(credentialText()).toBe('No sign-in stored')
    expect(credentialText({ source: 'legacy', username: 'rita', remember: false, updated_at: '2026-12-21T09:00:00Z' })).toBe('Signed in as rita until you sign out of Iglu')
    expect(credentialText({ source: 'legacy', username: 'rita', remember: true, updated_at: '2026-12-21T09:00:00Z' })).toMatch(/^Signed in as rita, saved /)
  })
})
