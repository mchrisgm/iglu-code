import { expect, test } from 'vitest'
import { policyReference, signInErrorMessage } from './signInErrors'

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

test('the reference for IT is shown only if it is shaped like a correlation ID', () => {
  expect(policyReference('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b')).toBe('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b')
  expect(policyReference(null)).toBeUndefined()
  expect(policyReference('call 0800 123 456 to fix this')).toBeUndefined()
  expect(policyReference('7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b<script>')).toBeUndefined()
})
