import { describe, expect, it } from 'vitest'
import type { CABundle } from '../api/client'
import { bodyOf, draftOf, expiry, keptBundle } from './bundleView'

const cert = (not_after: string, ca = true) => ({ subject: 'CN=Firm Root CA', issuer: 'CN=Firm Root CA', not_before: '2026-01-01T00:00:00Z', not_after, fingerprint: 'ab'.repeat(32), ca })
const bundle: CABundle = {
  id: 'firm-root', name: 'Firm root', pem: '-----BEGIN CERTIFICATE-----\n…', certificates: [cert('2030-01-01T00:00:00Z')], notes: 'From PKI', version: 3, updated_at: '2026-12-01T00:00:00Z',
}
const now = new Date('2026-12-20T00:00:00Z')

describe('draftOf and bodyOf', () => {
  it('copies a bundle, starts a new one empty, and sends no id', () => {
    expect(draftOf(bundle)).toEqual({ id: 'firm-root', name: 'Firm root', pem: bundle.pem, notes: 'From PKI' })
    expect(draftOf(undefined)).toEqual({ id: '', name: '', pem: '', notes: '' })
    expect(bodyOf({ id: 'x', name: ' Firm ', pem: 'p', notes: ' n ' })).toEqual({ name: 'Firm', pem: 'p', notes: 'n' })
  })
})

describe('expiry', () => {
  it('says whether a certificate is expired, ends within 30 days, or is fine', () => {
    expect(expiry(cert('2026-12-19T00:00:00Z'), now)).toBe('expired')
    expect(expiry(cert('2027-01-10T00:00:00Z'), now)).toBe('soon')
    expect(expiry(cert('2030-01-01T00:00:00Z'), now)).toBe('ok')
  })
})

describe('keptBundle', () => {
  it('takes back a draft of the right shape only', () => {
    expect(keptBundle(draftOf(bundle))).toEqual(draftOf(bundle))
    expect(keptBundle({ ...draftOf(bundle), pem: 1 })).toBeUndefined()
    expect(keptBundle(null)).toBeUndefined()
  })
})
