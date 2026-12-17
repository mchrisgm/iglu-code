import { expect, it } from 'vitest'
import { endedMessage } from './profileCopy'

it('says how many other sessions were signed out', () => {
  expect(endedMessage(0)).toBe('No other sessions were signed in.')
  expect(endedMessage(1)).toBe('1 other session signed out.')
  expect(endedMessage(2)).toBe('2 other sessions signed out.')
  expect(endedMessage(11)).toBe('11 other sessions signed out.')
})
