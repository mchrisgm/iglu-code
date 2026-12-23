import type { components } from '../api/schema'

export type SharedView = components['schemas']['SharedView']
export type IglooShare = components['schemas']['IglooShare']
export type IglooShares = components['schemas']['IglooShares']

/** Why there are no files to look at now, if so (spec §12.14). */
export function stateWords(v: SharedView): string | undefined {
  if (v.state === 'ready') return undefined
  if (v.state === 'starting' || (v.state === 'saved' && v.starts)) return 'The igloo is starting. Its files show here when it is ready.'
  if (v.state === 'saved') return v.kind === 'support' ? 'The igloo is not running. Start it from the live console to look at its files.' : 'The owner must start the igloo to share files.'
  return 'You can’t look at this igloo just now. Try again later.'
}

const badges = {
  ready: { tone: 'running', label: 'Running' },
  starting: { tone: 'info', label: 'Starting' },
  saved: { tone: 'neutral', label: 'Not running' },
  unavailable: { tone: 'neutral', label: 'Not available' },
} as const

export const stateBadge = (v: SharedView) => badges[v.state]

/** What the visitor may do, in a badge. */
export const looksInWords = (v: SharedView) => (v.kind !== 'support' ? 'Read only' : `Support access: ${v.level === 'workspace' ? 'workspace' : 'files'}`)

/** The folders to open so that a file shows in the tree. */
export const openFolders = (path: string) => {
  const parts = path.split('/').slice(0, -1)
  return parts.map((_, i) => parts.slice(0, i + 1).join('/'))
}

export type ShareDraft = { user: string; days: string; message: string }

/** What is wrong with a new share, by the field the server names. */
export function problemsOf(d: ShareDraft, maxDays: number): { user_id?: string; days?: string } {
  const days = /^\d+$/.test(d.days.trim()) ? Number(d.days) : 0
  return {
    ...(!d.user && { user_id: 'Choose a person.' }),
    ...((days < 1 || days > maxDays) && { days: maxDays === 1 ? 'Your policies let a share last 1 day.' : `Enter a number of days from 1 to ${maxDays}.` }),
  }
}

export type Piece = { text: string; kind?: 'comment' | 'string' | 'number' | 'keyword' }

type Family = { files: string; comment: string; words: Set<string>; anyCase?: boolean }

const words = (list: string) => new Set(list.split(' '))
const literals = 'true false null'
const sql = words(
  `${literals} add all alter and as asc begin between by case commit create cross default delete desc distinct drop else end exists from full group having if in index inner insert into is join key left like limit not on or order outer primary references replace returning right rollback select set table then union unique update using values view when where with`,
)
const code = words(
  `${literals} None True False and as assert async await break case catch chan class const continue def default defer del do elif else enum esac except export extends extern fi final finally fn for from func function global go goto if impl implements import in instanceof interface is lambda let local match mod module mut namespace new nil nonlocal not of or override package pass private protected pub public raise readonly return select self static struct super switch then this throw throws trait try type typeof undefined unsafe use using var void where while with yield`,
)

// A string or comment that is never closed runs to the end of its line or text, so each character is read once however the text is made.
const families: Family[] = [
  { files: 'c cc cpp cs go h hpp java js jsx kt mjs php rs scala swift ts tsx', comment: String.raw`\/\/.*|\/\*[^]*?(?:\*\/|$)`, words: code },
  { files: 'bash jl makefile ps1 py r rb sh zsh', comment: '#.*', words: code },
  { files: 'cfg conf dockerfile ini properties tf toml yaml yml', comment: '#.*', words: words(literals) },
  { files: 'json jsonc', comment: String.raw`\/\/.*`, words: words(literals) },
  { files: 'css scss', comment: String.raw`\/\*[^]*?(?:\*\/|$)`, words: new Set() },
  { files: 'sql', comment: String.raw`--.*|\/\*[^]*?(?:\*\/|$)`, words: sql, anyCase: true },
]

const quoted = String.raw`"""[^]*?(?:"""|$)|'''[^]*?(?:'''|$)|"(?:\\.|[^"\\\n])*"?|'(?:\\.|[^'\\\n]){0,200}'|` + '`(?:\\\\[^]|[^`\\\\])*`?'

/** Splits a file into plain and coloured pieces: a tiny tokenizer for common languages, plain for all else (spec §12.14). */
export function colourText(text: string, path: string): Piece[] {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase()
  const family = families.find((f) => f.files.split(' ').includes(name.slice(name.lastIndexOf('.') + 1)))
  // shortcut: a longer file is plain, as thousands of coloured pieces make the page slow; draw only what is on screen if people miss it.
  if (!family || text.length > 200_000) return [{ text }]
  const token = new RegExp(`(?<comment>${family.comment})|(?<string>${quoted})|(?<number>\\b\\d[\\w.]*)|(?<word>[A-Za-z_]\\w*)`, 'g')
  const out: Piece[] = []
  let at = 0
  for (const m of text.matchAll(token)) {
    const kind = m.groups?.comment !== undefined ? 'comment' : m.groups?.string !== undefined ? 'string' : m.groups?.number !== undefined ? 'number' : family.words.has(family.anyCase ? m[0].toLowerCase() : m[0]) ? 'keyword' : undefined
    if (!kind) continue
    if (m.index > at) out.push({ text: text.slice(at, m.index) })
    out.push({ text: m[0], kind })
    at = m.index + m[0].length
  }
  if (at < text.length) out.push({ text: text.slice(at) })
  return out
}
