import { expect, test } from 'vitest'
import { signInErrorMessage, signInReference } from './signInErrors'

test('no code means no message', () => {
  expect(signInErrorMessage(null)).toBeUndefined()
  expect(signInErrorMessage('')).toBeUndefined()
})

test('access_denied tells the person who to contact', () => {
  expect(signInErrorMessage('access_denied')).toMatch(/Contact IT/)
})

test('any other code, including one an attacker wrote, gets the generic text', () => {
  const generic = signInErrorMessage('sign_in_failed')
  expect(generic).toMatch(/Try again/)
  expect(signInErrorMessage('<img src=x onerror=alert(1)>')).toBe(generic)
})

test('policy uses the wording the firm expects', () => {
  expect(signInErrorMessage('policy')).toBe('Your device or sign-in doesn’t meet the firm’s access policy. Contact IT.')
})

test('a failure at the firm’s own provider names it', () => {
  expect(signInErrorMessage('sign_in_failed', 'Okta')).toBe('Sign-in with Okta didn’t complete. Try again.')
  expect(signInErrorMessage('provider_down', 'Okta')).toMatch(/can’t reach Okta/)
  expect(signInErrorMessage('provider_down')).toMatch(/can’t reach the sign-in provider/)
  expect(signInErrorMessage('not_fresh', 'Okta')).toMatch(/still signed in/)
  expect(signInReference('0123456789abcdef0123456789abcdef')).toBe('0123456789abcdef0123456789abcdef')
})

test('the reference for IT is shown only if it is shaped like a correlation ID', () => {
  expect(signInReference('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b')).toBe('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b')
  expect(signInReference(null)).toBeUndefined()
  expect(signInReference('call 0800 123 456 to fix this')).toBeUndefined()
  expect(signInReference('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b<script>')).toBeUndefined()
})
