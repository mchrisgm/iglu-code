import type { AIProvider } from '../api/client'

/** An AI provider as the form holds it: the lists as one entry per line. */
export type AIProviderDraft = { id: string; name: string; description: string; domains: string; extensions: string; viaGateway: boolean; termsURL: string; enabled: boolean }

export function draftOf(p: AIProvider | undefined): AIProviderDraft {
  if (!p) return { id: '', name: '', description: '', domains: '', extensions: '', viaGateway: false, termsURL: '', enabled: true }
  return {
    id: p.id,
    name: p.name,
    description: p.description,
    domains: p.egress_domains.join('\n'),
    extensions: p.extension_ids.join('\n'),
    viaGateway: p.via_gateway,
    termsURL: p.data_terms_url,
    enabled: p.enabled,
  }
}

/** One entry per line or comma, blanks dropped. */
export function linesOf(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((l) => l.trim())
    .filter(Boolean)
}

/** The request body for a draft. */
export function bodyOf(d: AIProviderDraft) {
  return {
    name: d.name,
    description: d.description,
    egress_domains: linesOf(d.domains),
    extension_ids: linesOf(d.extensions),
    via_gateway: d.viaGateway,
    data_terms_url: d.termsURL.trim(),
    enabled: d.enabled,
  }
}

/** A draft kept across a fresh sign-in, if it still has the draft's shape. */
export function keptDraft(kept: unknown): AIProviderDraft | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const k = kept as Record<string, unknown>
  if (![k.id, k.name, k.description, k.domains, k.extensions, k.termsURL].every((v) => typeof v === 'string')) return undefined
  if (typeof k.viaGateway !== 'boolean' || typeof k.enabled !== 'boolean') return undefined
  return k as unknown as AIProviderDraft
}
