import { describe, expect, it } from 'vitest'
import { itemFacts, itemTitle, stateBadge, summary, type EncryptionItem } from './encryptionView'

const item = (more: Partial<EncryptionItem> = {}): EncryptionItem => ({
  kind: 'igloo_storage', name: 'tank', where: 'pve1', state: 'encrypted', cipher: 'aes-256-gcm', keys_loaded: true, detail: 'rpool/igloos', ...more,
})

describe('encryption status', () => {
  it('names a storage with its node, and a folder by what is in it', () => {
    expect(itemTitle(item())).toBe('Igloo storage tank on pve1')
    expect(itemTitle(item({ kind: 'backup_storage', name: 'pbs', where: '' }))).toBe('Backup storage pbs')
    expect(itemTitle(item({ kind: 'archive_storage', name: 'cold', where: 'pve1' }))).toBe('Archive storage cold on pve1')
    expect(itemTitle(item({ name: '', where: '' }))).toBe('Igloo storage')
    expect(itemTitle(item({ kind: 'drives', name: '/srv/iglu/drives' }))).toBe('Network drives on pve1')
    expect(itemTitle(item({ kind: 'folder', name: 'Download staging', where: '/srv/staging' }))).toBe('Download staging')
    expect(itemTitle(item({ kind: 'other', name: '/srv/old' }))).toBe('/srv/old on pve1')
  })
  it('says what the check looked at, and when a key is missing', () => {
    expect(itemFacts(item())).toEqual(['aes-256-gcm', 'rpool/igloos'])
    expect(itemFacts(item({ keys_loaded: false }))).toEqual(['aes-256-gcm', 'Keys are not loaded', 'rpool/igloos'])
    expect(itemFacts(item({ kind: 'folder', where: '/srv/staging', detail: '' }))).toEqual(['/srv/staging', 'aes-256-gcm'])
    expect(itemFacts(item({ state: 'unencrypted', cipher: '', keys_loaded: false }))).toEqual(['rpool/igloos'])
    expect(itemFacts(item({ state: 'unchecked', cipher: '', keys_loaded: false, detail: '' }))).toEqual(['No check has reported on it yet'])
  })
  it('never says green in words for anything but encrypted', () => {
    expect(stateBadge('encrypted')).toEqual({ tone: 'success', text: 'Encrypted' })
    for (const s of ['unencrypted', 'stale', 'unchecked'] as const) expect(stateBadge(s).tone).not.toBe('success')
  })
  it('counts what is not known to be encrypted, leaving out folders that are not Iglu’s', () => {
    const bad = item({ state: 'stale' })
    expect(summary({ encrypted: true, items: [item(), item({ kind: 'other', state: 'unencrypted' })] })).toBe('Everything Iglu keeps was found encrypted in the last 7 days.')
    expect(summary({ encrypted: false, items: [item(), bad, item({ kind: 'other', state: 'unencrypted' })] })).toBe('1 of 2 is not known to be encrypted.')
    expect(summary({ encrypted: false, items: [bad, bad] })).toBe('2 of 2 are not known to be encrypted.')
  })
})
