import type { SettingDefinition } from '../api/client'
import type { components } from '../api/schema'
import { showValue } from './settingsView'

export type TransferChoices = components['schemas']['TransferChoices']
export type TransferCheck = components['schemas']['TransferCheck']
export type TransferOffer = components['schemas']['TransferOffer']

// What the server says about the recipient, said to the recipient.
const toRecipient: Partial<Record<NonNullable<TransferCheck['code']>, string>> = {
  barrier: 'An information barrier keeps this igloo from you.',
  template_not_allowed: 'Your policies don’t let you use its template.',
  disk_too_large: 'Its disk is larger than your policies allow, and a disk can’t be made smaller.',
  igloo_limit: 'You have as many igloos as you may. Delete one first, or ask for more under My access.',
  repo_access: 'You need access to all of its repositories first.',
}

/** Why the igloo can't go to its recipient, for them (`mine`) or for whoever offers it. */
export const stopText = (c: TransferCheck, mine: boolean) => (mine && c.code && toRecipient[c.code]) || c.why || ''

/** What changes about the igloo on its way, a sentence each. `to` is the recipient's name, absent when they read it. */
export function changesOf(c: TransferCheck, name: string, to?: string): string[] {
  const out: string[] = []
  if (c.name !== name) out.push(`Its name becomes ${c.name}, as ${to ? `${to} has` : 'you have'} another ${name}.`)
  const hidden = c.data_hidden > 0 ? [`${c.data_hidden} you can’t see`] : []
  const data = [...c.data, ...hidden]
  if (data.length > 0) out.push(`Its data sources are detached: ${new Intl.ListFormat('en', { type: 'conjunction' }).format(data)}.`)
  if (c.jobs > 0) out.push(c.jobs === 1 ? 'Its job is deleted.' : `Its ${c.jobs} jobs are deleted.`)
  if (c.sites > 0) out.push(c.sites === 1 ? 'Its hosted site is taken offline.' : `Its ${c.sites} hosted sites are taken offline.`)
  if (c.program_points > 0)
    out.push(c.program_points === 1 ? 'A save point with running programs is deleted, as it holds its owner’s secrets.' : `${c.program_points} save points with running programs are deleted, as they hold its owner’s secrets.`)
  return out
}

/** A setting that the recipient may not have as it is, as what it becomes. */
export function settingLine(s: TransferCheck['settings'][number]): string {
  const d = { unit: s.unit } as SettingDefinition // all that showing a value needs
  return `${showValue(d, s.after)} instead of ${showValue(d, s.before)}`
}

const words = {
  yes: { word: 'Has access', tone: 'success' },
  no: { word: 'No access', tone: 'danger' },
  unknown: { word: 'Not known', tone: 'info' },
} as const

/** Whether the recipient reaches a repository with their own account. */
export const repoWord = (access: TransferCheck['repos'][number]['access']) => words[access]

/** What an offer is or how it ended, for the person reading it. */
export function offerLine(o: TransferOffer, me: string): string {
  const mine = o.to.id === me
  const ig = o.igloo_name
  switch (o.status) {
    case 'handing_over':
      return `${ig} is on its way to ${mine ? 'you' : o.to.name}.`
    case 'accepted':
      return mine ? `${ig} is yours now.` : `${o.to.name} has ${ig} now.`
    case 'declined':
      return `${mine ? 'You' : o.to.name} declined ${ig}.`
    case 'withdrawn':
      return `The offer of ${ig} was withdrawn.`
    case 'expired':
      return `The offer of ${ig} ended without an answer.`
  }
  const whose = o.from.id === me ? `your igloo ${ig}` : `${o.from.name}’s igloo ${ig}`
  if (mine) return `${o.by.name} offers you ${o.by.id === o.from.id ? `the igloo ${ig}` : whose}.`
  if (o.by.id === me) return `You offered ${o.from.id === me ? ig : whose} to ${o.to.name}.`
  return `${o.by.name} offered ${whose} to ${o.to.name}.`
}
