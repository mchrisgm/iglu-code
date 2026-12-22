import { expect, test } from 'vitest'
import { keptKey, keyProblem, newKey } from './sshKeyView'

test('a private key is stopped in the browser', () => {
  expect(keyProblem('-----BEGIN OPENSSH PRIVATE KEY----- b3Bl')).toContain('not sent')
  expect(keyProblem('  ')).toContain('.pub')
  expect(keyProblem('ssh-ed25519 AAAA alice@laptop')).toBeUndefined()
})

test('only a key kept over a sign-in opens the form again', () => {
  expect(keptKey({ label: 'Laptop', public_key: 'ssh-ed25519 AAAA', expires_in_days: '30' })).toEqual({ label: 'Laptop', public_key: 'ssh-ed25519 AAAA', expires_in_days: '30' })
  expect(keptKey({ public_key: 7 })).toEqual(newKey)
  expect(keptKey({ name: 'A role' })).toBeUndefined()
  expect(keptKey(undefined)).toBeUndefined()
})
