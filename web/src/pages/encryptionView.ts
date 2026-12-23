import type { components } from '../api/schema'

export type EncryptionStatus = components['schemas']['StorageEncryption']
export type EncryptionItem = components['schemas']['StorageEncryptionItem']

/** What an item is, with the node it is on. */
export function itemTitle(i: EncryptionItem): string {
  const on = i.where && ` on ${i.where}`
  switch (i.kind) {
    case 'igloo_storage':
      return `Igloo storage ${i.name}${on}`.trim()
    case 'backup_storage':
      return `Backup storage ${i.name}${on}`
    case 'archive_storage':
      return `Archive storage ${i.name}${on}`
    case 'export_storage':
      return `Export storage ${i.name}${on}`
    case 'drives':
      return `Network drives${on}`
    case 'other':
      return i.name + on
    default:
      return i.name
  }
}

/** What is known of an item: where it is, its cipher and what the check looked at. */
export function itemFacts(i: EncryptionItem): string[] {
  return [
    i.kind === 'folder' || i.kind === 'database' ? i.where : '',
    i.cipher,
    i.cipher && !i.keys_loaded ? 'Keys are not loaded' : '',
    i.detail || (i.state === 'unchecked' ? 'No check has reported on it yet' : ''),
  ].filter(Boolean)
}

const states = {
  encrypted: { tone: 'success', text: 'Encrypted' },
  unencrypted: { tone: 'danger', text: 'Not encrypted' },
  stale: { tone: 'danger', text: 'Check is too old' },
  unchecked: { tone: 'neutral', text: 'Not checked' },
} as const

export const stateBadge = (state: EncryptionItem['state']) => states[state]

/** The state of everything in one sentence. Folders that are not Iglu's do not count. */
export function summary(s: Pick<EncryptionStatus, 'encrypted' | 'items'>): string {
  if (s.encrypted) return 'Everything Iglu keeps was found encrypted in the last 7 days.'
  const counted = s.items.filter((i) => i.kind !== 'other')
  const bad = counted.filter((i) => i.state !== 'encrypted').length
  return `${bad} of ${counted.length} ${bad === 1 ? 'is' : 'are'} not known to be encrypted.`
}
