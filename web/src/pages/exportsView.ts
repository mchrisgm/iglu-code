import type { components } from '../api/schema'

export type IglooExport = components['schemas']['IglooExport']
export type IglooExports = components['schemas']['IglooExports']
export type TemplateVersion = components['schemas']['TemplateVersion']

export const statuses: Record<IglooExport['status'], { word: string; tone: 'info' | 'success' | 'danger' | 'neutral' }> = {
  making: { word: 'Being made', tone: 'info' },
  ready: { word: 'Ready', tone: 'success' },
  failed: { word: 'Failed', tone: 'danger' },
  gone: { word: 'File removed', tone: 'danger' },
  unreachable: { word: 'Can’t be read', tone: 'danger' },
  found: { word: 'From elsewhere', tone: 'neutral' },
}

/** What an export is called: its igloo, or the file that Iglu knows nothing about. */
export const exportName = (e: IglooExport) => e.igloo ?? e.file

/** An export that a new igloo can be made from. */
export const importable = (e: IglooExport) => e.status === 'ready' || e.status === 'found'

/** An export that Iglu has a record of and can let go. */
export const deletable = (e: IglooExport) => ['ready', 'failed', 'gone'].includes(e.status)

/** What deleting an export does, for the question before it. */
export const deleteText = (e: IglooExport) =>
  e.status === 'ready' ? 'Its file is removed from the export storage and can’t be brought back. Igloos already made from it stay.' : 'It has no file on the export storage any more. This removes it from the list.'

/** Why an import was refused, said about the person it is for. */
export function importProblem(code: string, detail: string, name: string, to: string): { name?: string; other?: string } {
  if (code === 'name_taken') return { name: `${to} already has an igloo called ${name}. Choose another name.` }
  if (code === 'bad_name') return { name: detail }
  const theirs: Record<string, string> = { igloo_limit: `${to} has as many igloos as they may.`, running_limit: `${to} has as many running igloos as they may.` }
  return { other: theirs[code] ?? (detail || 'Unable to import the igloo. Check your connection and try again.') }
}
