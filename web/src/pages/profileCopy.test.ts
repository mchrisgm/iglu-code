import { expect, it } from 'vitest'
import { endedMessage, groupsRefreshed, profileNotice } from './profileCopy'

it('says how many other sessions were signed out', () => {
  expect(endedMessage(0)).toBe('No other sessions were signed in.')
  expect(endedMessage(1)).toBe('1 other session signed out.')
  expect(endedMessage(2)).toBe('2 other sessions signed out.')
  expect(endedMessage(11)).toBe('11 other sessions signed out.')
})



const notice = (query: string) => profileNotice(new URLSearchParams(query))

it('turns a result code in the address into fixed words', () => {
  expect(notice('linked=github')).toEqual({ tone: 'ok', text: 'GitHub linked. You can sign in with either account.' })
  expect(notice('unlinked=microsoft')).toEqual({ tone: 'ok', text: 'Microsoft unlinked.' })
  expect(notice('link_error=taken')?.tone).toBe('error')
  expect(notice('link_error=taken')?.text).toContain('belongs to someone else')
  expect(notice('link_error=already')?.text).toContain('Unlink it first')
  expect(notice('link_error=denied')?.text).toContain('doesn’t have access')
  expect(notice('link_error=failed')?.text).toBe('Linking didn’t complete. Try again.')
})

it('never shows text from the address', () => {
  expect(notice('link_error=%3Cb%3Epwned%3C%2Fb%3E')?.text).toBe('Linking didn’t complete. Try again.')
  expect(notice('linked=%3Cb%3Epwned')).toBeUndefined()
  expect(notice('unlinked=okta')).toBeUndefined()
  expect(notice('')).toBeUndefined()
})

it('knows from the address that the groups were just checked, and nothing else', () => {
  expect(groupsRefreshed(new URLSearchParams('groups=refreshed'))).toBe(true)
  expect(groupsRefreshed(new URLSearchParams('groups=%3Cb%3E'))).toBe(false)
  expect(groupsRefreshed(new URLSearchParams('linked=github'))).toBe(false)
})
