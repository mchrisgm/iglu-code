import { describe, expect, it } from 'vitest'
import type { PackageProfile } from '../api/client'
import { bodyOf, draftOf, keptProfile, moved, shown } from './profileView'

const profile: PackageProfile = {
  id: 'data-science', name: 'Data science', description: 'Python and npm through Nexus',
  entries: { pip: ['nexus-pypi', 'extra-pypi'], npm: ['nexus-npm'], conda: ['conda-main'] },
  options: {
    pip: { timeout: 30, require_hashes: true, no_binary: 'numpy' },
    npm: { fund: false, scopes: { '@firm': 'nexus-npm', '@ml': 'ml-npm' } },
    conda: { default_channels: ['main', 'r'], custom_channels: { bio: 'https://conda.firm.example/bio' } },
  },
  version: 4, updated_at: '2026-12-01T00:00:00Z',
}

describe('draftOf and bodyOf', () => {
  it('turn options into what the form holds and back', () => {
    const d = draftOf(profile)
    expect(d.options.pip).toEqual({ timeout: '30', require_hashes: 'true', no_binary: 'numpy' })
    expect(d.options.npm).toEqual({ fund: 'false', scopes: '@firm=nexus-npm\n@ml=ml-npm' })
    expect(d.options.conda).toEqual({ default_channels: 'main\nr', custom_channels: 'bio=https://conda.firm.example/bio' })
    expect(bodyOf(d)).toEqual({ name: 'Data science', description: 'Python and npm through Nexus', entries: profile.entries, options: profile.options })
  })
  it('leaves out what is unset, and package managers with no registry', () => {
    const d = draftOf(undefined)
    d.name = ' Web '
    d.entries = { npm: ['nexus-npm'], pip: [] }
    d.options = { npm: { audit: '', fund: 'false', scopes: '  ' }, pip: { timeout: '30' } }
    expect(bodyOf(d)).toEqual({ name: 'Web', description: '', entries: { npm: ['nexus-npm'] }, options: { npm: { fund: false } } })
  })
  it('passes on what it cannot read, for the server to refuse', () => {
    const d = draftOf(undefined)
    d.entries = { pip: ['a'], npm: ['b'] }
    d.options = { pip: { timeout: 'soon' }, npm: { scopes: '@firm' } }
    expect(bodyOf(d).options).toEqual({ pip: { timeout: 'soon' }, npm: { scopes: { '@firm': '' } } })
  })
  it('keeps an apt signing key as pasted, ending in a newline', () => {
    const d = draftOf(undefined)
    d.entries = { apt: ['deb'] }
    d.options = { apt: { signing_key: '\n-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmDME\n-----END PGP PUBLIC KEY BLOCK-----  ' } }
    expect(bodyOf(d).options).toEqual({ apt: { signing_key: '-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmDME\n-----END PGP PUBLIC KEY BLOCK-----\n' } })
  })
})

describe('moved', () => {
  it('moves a registry one place and stays inside the list', () => {
    expect(moved(['a', 'b', 'c'], 2, -1)).toEqual(['a', 'c', 'b'])
    expect(moved(['a', 'b'], 0, -1)).toEqual(['a', 'b'])
  })
})

describe('shown', () => {
  it('says an option’s value in words', () => {
    expect(shown(true)).toBe('Yes')
    expect(shown(false)).toBe('No')
    expect(shown(30)).toBe('30')
    expect(shown(['main', 'r'])).toBe('main, r')
    expect(shown({ '@firm': 'nexus-npm' })).toBe('@firm → nexus-npm')
  })
})

describe('keptProfile', () => {
  it('takes back a draft of the right shape only', () => {
    expect(keptProfile(draftOf(profile))).toEqual(draftOf(profile))
    expect(keptProfile({ ...draftOf(profile), entries: { pip: 'nexus' } })).toBeUndefined()
    expect(keptProfile({ ...draftOf(profile), options: { pip: { timeout: 30 } } })).toBeUndefined()
    expect(keptProfile('x')).toBeUndefined()
  })
})
