import type { components } from '../api/schema'

export type SettingsVersion = components['schemas']['EditorSettingsVersion']

/** One version in the list: when it was saved and by which igloo. */
export const versionText = (v: SettingsVersion, newest: boolean, when: (d: Date) => string) =>
  `${when(new Date(v.updated_at))}${v.igloo ? `, from ${v.igloo}` : ''}${newest ? ' (new igloos start with this)' : ''}`

/** The name a file is saved under: a snippet without its folder. */
export const downloadName = (name: string) => name.slice(name.lastIndexOf('/') + 1)
