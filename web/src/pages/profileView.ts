import type { PackageEcosystem, PackageProfile } from '../api/client'

type Kind = 'bool' | 'int' | 'text' | 'list' | 'map' | 'key'
export type OptionDef = { key: string; kind: Kind; label: string; help?: string }

const mirrorOf: OptionDef = { key: 'mirror_of', kind: 'text', label: 'Mirror of', help: 'Which repositories the registry stands in for. Leave empty for all (*).' }

/** The options a profile may set for each package manager, as the server allows them (spec §9.2). */
export const optionDefs: Partial<Record<PackageEcosystem, OptionDef[]>> = {
  pip: [
    { key: 'timeout', kind: 'int', label: 'Timeout (seconds)' },
    { key: 'retries', kind: 'int', label: 'Retries' },
    { key: 'require_hashes', kind: 'bool', label: 'Require hashes' },
    { key: 'no_binary', kind: 'text', label: 'No binary', help: 'Packages to build from source, comma-separated, or :all:.' },
    { key: 'only_binary', kind: 'text', label: 'Only binary', help: 'Packages never built from source, comma-separated, or :all:.' },
  ],
  npm: [
    { key: 'strict_ssl', kind: 'bool', label: 'Strict SSL' },
    { key: 'always_auth', kind: 'bool', label: 'Always send credentials' },
    { key: 'audit', kind: 'bool', label: 'Audit on install' },
    { key: 'fund', kind: 'bool', label: 'Show funding messages' },
    { key: 'ignore_scripts', kind: 'bool', label: 'Ignore install scripts' },
    { key: 'scopes', kind: 'map', label: 'Scoped registries', help: 'One per line: @scope=registry id. The registry must be an npm one.' },
  ],
  apt: [
    { key: 'suite', kind: 'text', label: 'Suite', help: 'Leave empty for bookworm.' },
    { key: 'components', kind: 'text', label: 'Components', help: 'Leave empty for main.' },
    { key: 'signing_key', kind: 'key', label: 'Signing key', help: 'The repository’s ASCII-armored public key (gpg --armor --export). apt then trusts only it for these registries.' },
  ],
  conda: [
    { key: 'channel_alias', kind: 'text', label: 'Channel alias' },
    { key: 'default_channels', kind: 'list', label: 'Default channels', help: 'One per line.' },
    { key: 'custom_channels', kind: 'map', label: 'Custom channels', help: 'One per line: name=https://address.' },
  ],
  maven: [mirrorOf],
  gradle: [mirrorOf],
  go: [
    { key: 'gonosumdb', kind: 'text', label: 'GONOSUMDB' },
    { key: 'goprivate', kind: 'text', label: 'GOPRIVATE' },
    { key: 'goflags', kind: 'text', label: 'GOFLAGS' },
  ],
}

/** A profile as the form holds it: every option as text ('' is unset; 'true' or 'false' for a yes or no). */
export type ProfileDraft = { id: string; name: string; description: string; entries: Record<string, string[]>; options: Record<string, Record<string, string>> }

const lines = (text: string) => text.split('\n').map((l) => l.trim()).filter(Boolean)

function toText(kind: Kind, v: unknown): string {
  if (kind === 'list' && Array.isArray(v)) return v.join('\n')
  if (kind === 'map' && typeof v === 'object' && v !== null) return Object.entries(v).map(([k, e]) => `${k}=${String(e)}`).join('\n')
  return v === undefined || v === null ? '' : String(v)
}

/** The typed value for what was typed; text that is no number is passed on, for the server to refuse by name. */
function fromText(kind: Kind, text: string): unknown {
  if (kind === 'bool') return text === 'true'
  if (kind === 'int') return /^\d+$/.test(text.trim()) ? Number(text.trim()) : text.trim()
  if (kind === 'list') return lines(text)
  if (kind === 'map')
    return Object.fromEntries(
      lines(text).map((l) => {
        const at = l.indexOf('=')
        return at < 0 ? [l, ''] : [l.slice(0, at).trim(), l.slice(at + 1).trim()]
      }),
    )
  if (kind === 'key') return `${text.trim()}\n`
  return text.trim()
}

export function draftOf(p: PackageProfile | undefined): ProfileDraft {
  if (!p) return { id: '', name: '', description: '', entries: {}, options: {} }
  const options: ProfileDraft['options'] = {}
  for (const [eco, set] of Object.entries(p.options)) {
    options[eco] = {}
    for (const def of optionDefs[eco as PackageEcosystem] ?? []) if (def.key in set) options[eco][def.key] = toText(def.kind, set[def.key])
  }
  return { id: p.id, name: p.name, description: p.description, entries: structuredClone(p.entries), options }
}

/** What the API takes: only package managers with a registry, and only options that are set. */
export function bodyOf(d: ProfileDraft) {
  const entries: Record<string, string[]> = {}
  const options: Record<string, Record<string, unknown>> = {}
  for (const [eco, ids] of Object.entries(d.entries)) {
    if (ids.length === 0) continue
    entries[eco] = ids
    const set: Record<string, unknown> = {}
    for (const def of optionDefs[eco as PackageEcosystem] ?? []) {
      const text = d.options[eco]?.[def.key] ?? ''
      if (text.trim() !== '') set[def.key] = fromText(def.kind, text)
    }
    if (Object.keys(set).length > 0) options[eco] = set
  }
  return { name: d.name.trim(), description: d.description.trim(), entries, options }
}

/** The list with the item at `index` moved by `by` places, unchanged if that leaves the list. */
export function moved<T>(list: T[], index: number, by: number): T[] {
  const to = index + by
  if (to < 0 || to >= list.length) return list
  const out = [...list]
  ;[out[index], out[to]] = [out[to], out[index]]
  return out
}

/** An option's value in words, for the read-only page. */
export function shown(v: unknown): string {
  if (typeof v === 'boolean') return v ? 'Yes' : 'No'
  if (Array.isArray(v)) return v.join(', ')
  if (typeof v === 'object' && v !== null) return Object.entries(v).map(([k, e]) => `${k} → ${String(e)}`).join(', ')
  return String(v)
}

const text = (v: unknown): v is string => typeof v === 'string'
const record = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** A draft kept while the person signed in again, if it still has the form's shape. */
export function keptProfile(kept: unknown): ProfileDraft | undefined {
  if (!record(kept) || ![kept.id, kept.name, kept.description].every(text) || !record(kept.entries) || !record(kept.options)) return undefined
  if (!Object.values(kept.entries).every((ids) => Array.isArray(ids) && ids.every(text))) return undefined
  if (!Object.values(kept.options).every((set) => record(set) && Object.values(set).every(text))) return undefined
  return kept as ProfileDraft
}
