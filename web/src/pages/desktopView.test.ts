import { expect, test } from 'vitest'
import { askFor, mostTries, told, transferText } from './desktopView'

test('a desktop that will come back is tried again, but not for ever', () => {
  expect(told({ code: 'not_ready', message: 'This desktop is getting ready.' })).toMatchObject({ title: 'The desktop is getting ready', then: 'retry' })
  expect(told({ code: 'guacd-519' }).then).toBe('retry')
  expect(told({ code: 'lost' }, mostTries - 1).then).toBe('retry')
  expect(told({ code: 'lost' }, mostTries).then).toBe('ask')
})

test('what Iglu says about an ending is shown, and only a sign-in helps who is signed out', () => {
  expect(told({ code: 'quarantined', message: 'This igloo is quarantined. Contact security.' })).toEqual({ title: 'This igloo is quarantined', text: 'This igloo is quarantined. Contact security.', then: 'stop' })
  expect(told({ code: 'signed_out', message: 'x' }).then).toBe('sign-in')
})

test('an ending the page does not know still says something', () => {
  expect(told({ code: 'new_code', message: 'A newer Iglu says this.' })).toMatchObject({ text: 'A newer Iglu says this.', then: 'ask' })
  expect(told({ code: 'guacd-515' }).text).toContain('error 515')
  expect(told({ code: 'unknown' }).text).toContain('Connect again')
})

test('the desktop is asked for in the pixels of the screen', () => {
  expect(askFor(360, 640, 3, 'Europe/London')).toBe('width=1080&height=1920&dpi=288&timezone=Europe%2FLondon')
  expect(askFor(1280.4, 719.6, 1, 'UTC')).toBe('width=1280&height=720&dpi=96&timezone=UTC')
})

test('a file says where it is, and why not', () => {
  expect(transferText({ id: 1, name: 'a', in: true, percent: 40, state: 'moving' })).toBe('Sending, 40%')
  expect(transferText({ id: 1, name: 'a', in: false, state: 'refused', why: 'It holds card numbers.' })).toBe('It holds card numbers.')
  expect(transferText({ id: 1, name: 'a', in: false, state: 'done' })).toBe('Downloaded')
})
