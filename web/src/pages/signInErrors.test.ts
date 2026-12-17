import { expect, test } from 'vitest'
import { signInErrorMessage } from './signInErrors'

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
