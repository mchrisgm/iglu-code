import type { CodeQualityBlockCount, CodeQualityProfile } from '../api/client'

/** A code-quality profile as the form holds it; the limit is text so a typo reaches the server to be refused by name. */
export type CodeQualityDraft = { id: string; name: string; description: string; hooks: string[]; maxFileKB: string; ruffTOML: string; prettierrc: string }

export function draftOf(p: CodeQualityProfile | undefined): CodeQualityDraft {
  if (!p) return { id: '', name: '', description: '', hooks: [], maxFileKB: '5120', ruffTOML: '', prettierrc: '{}\n' }
  return { id: p.id, name: p.name, description: p.description, hooks: [...p.hooks], maxFileKB: String(p.max_file_kb), ruffTOML: p.ruff_toml, prettierrc: p.prettierrc }
}

/** The request body for a draft; an unreadable limit is sent as -1, which the server refuses on max_file_kb. */
export function bodyOf(d: CodeQualityDraft) {
  const kb = d.maxFileKB.trim()
  return {
    name: d.name,
    description: d.description,
    hooks: d.hooks,
    max_file_kb: /^\d+$/.test(kb) ? Number(kb) : -1,
    ruff_toml: d.ruffTOML,
    prettierrc: d.prettierrc,
  }
}

/** Turns a check on or off, keeping the catalogue's order. */
export function toggled(order: string[], hooks: string[], id: string, on: boolean): string[] {
  const set = new Set(hooks)
  if (on) set.add(id)
  else set.delete(id)
  return order.filter((h) => set.has(h))
}

/** "5 MB" or "700 KB": how the large-file limit reads. */
export function sizeText(kb: number): string {
  return kb >= 1024 && kb % 1024 === 0 ? `${kb / 1024} MB` : `${kb} KB`
}

const text = (v: unknown): v is string => typeof v === 'string'

/** A draft kept across a fresh sign-in, if it still has the draft's shape. */
export function keptDraft(kept: unknown): CodeQualityDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const k = kept as Record<string, unknown>
  if (![k.id, k.name, k.description, k.maxFileKB, k.ruffTOML, k.prettierrc].every(text)) return undefined
  if (!Array.isArray(k.hooks) || !k.hooks.every(text)) return undefined
  return k as unknown as CodeQualityDraft
}

/** The report's rows by group, busiest group first, each with its weeks newest first and its total. */
export function blocksByGroup(rows: CodeQualityBlockCount[]): { id: string; name: string; total: number; weeks: { week: string; blocks: number }[] }[] {
  const groups = new Map<string, { id: string; name: string; total: number; weeks: { week: string; blocks: number }[] }>()
  for (const r of rows) {
    const g = groups.get(r.group_id) ?? { id: r.group_id, name: r.group_name, total: 0, weeks: [] }
    g.total += r.blocks
    g.weeks.push({ week: r.week, blocks: r.blocks })
    groups.set(r.group_id, g)
  }
  for (const g of groups.values()) g.weeks.sort((a, b) => b.week.localeCompare(a.week))
  return [...groups.values()].sort((a, b) => b.total - a.total || a.name.localeCompare(b.name))
}
