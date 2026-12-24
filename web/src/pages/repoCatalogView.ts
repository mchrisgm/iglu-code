import type { components } from '../api/schema'

export type NamingRule = components['schemas']['NamingRule']
export type RepoLocation = components['schemas']['RepoLocation']
export type RepoTemplate = components['schemas']['RepoTemplate']
export type BranchProtection = components['schemas']['BranchProtectionProfile']
/** Where Iglu has an identity to protect branches with. */
export type Identities = { github: boolean; azure_devops: boolean }
export type NamePreview = components['schemas']['NamePreview']
type RuleBody = components['schemas']['NamingRuleDraft']
type LocationBody = components['schemas']['RepoLocationDraft']
type TemplateBody = components['schemas']['RepoTemplateDraft']
type ProtectionBody = components['schemas']['BranchProtectionProfileDraft']

/** A list typed as text: split on commas and line breaks, blanks dropped, each kept once. */
export const splitList = (text: string): string[] => [
  ...new Set(
    text
      .split(/[,\n]/)
      .map((w) => w.trim())
      .filter(Boolean),
  ),
]

/** A list typed one per line, for names that may hold commas. */
const splitLines = (text: string): string[] => [...new Set(text.split('\n').map((w) => w.trim()).filter(Boolean))]

/** A number typed as text, or nothing when the box is empty so the server's default applies. */
const count = (text: string): number | undefined => (text.trim() === '' ? undefined : Number(text))

export type RuleDraft = {
  id: string
  name: string
  description: string
  applies_to: RuleBody['applies_to']
  template: string
  allowed_pattern: string
  min_len: string
  max_len: string
  case: NonNullable<RuleBody['case']>
  separator: NonNullable<RuleBody['separator']>
  reserved: string
  uniqueness: NonNullable<RuleBody['uniqueness']>
  user_editable: NonNullable<RuleBody['user_editable']>
}

export const ruleDraft = (r?: NamingRule): RuleDraft => ({
  id: r?.id ?? '',
  name: r?.name ?? '',
  description: r?.description ?? '',
  applies_to: r?.applies_to ?? 'repo',
  template: r?.template ?? '{project|kebab}',
  allowed_pattern: r?.allowed_pattern ?? '',
  min_len: r?.min_len ? String(r.min_len) : '',
  max_len: r?.max_len ? String(r.max_len) : '',
  case: r?.case ?? 'lower',
  separator: r?.separator ?? '-',
  reserved: (r?.reserved_words ?? []).join(', '),
  uniqueness: r?.uniqueness ?? 'provider_org',
  user_editable: r?.user_editable ?? 'locked',
})

export const ruleBody = (d: RuleDraft): RuleBody => ({
  name: d.name.trim(),
  description: d.description.trim(),
  applies_to: d.applies_to,
  template: d.template,
  allowed_pattern: d.allowed_pattern,
  min_len: count(d.min_len),
  max_len: count(d.max_len),
  case: d.case,
  separator: d.separator,
  reserved_words: splitList(d.reserved),
  uniqueness: d.uniqueness,
  user_editable: d.user_editable,
})

export type LocationDraft = {
  id: string
  name: string
  description: string
  provider: LocationBody['provider']
  org: string
  ado_project: string
  github_team_slug: string
  default_visibility: NonNullable<LocationBody['default_visibility']>
  allowed_visibilities: NonNullable<LocationBody['allowed_visibilities']>
  default_branch: string
  branch_protection_profile_id: string
  enabled: boolean
}

export const locationDraft = (l?: RepoLocation): LocationDraft => ({
  id: l?.id ?? '',
  name: l?.name ?? '',
  description: l?.description ?? '',
  provider: l?.provider ?? 'github',
  org: l?.org ?? '',
  ado_project: l?.ado_project ?? '',
  github_team_slug: l?.github_team_slug ?? '',
  default_visibility: l?.default_visibility ?? 'private',
  allowed_visibilities: l?.allowed_visibilities ?? ['private'],
  default_branch: l?.default_branch ?? 'main',
  branch_protection_profile_id: l?.branch_protection_profile_id ?? '',
  enabled: l?.enabled ?? true,
})

/** Only the provider's own fields go: a GitHub location has no Azure DevOps project, and the reverse. */
export const locationBody = (d: LocationDraft): LocationBody => ({
  name: d.name.trim(),
  description: d.description.trim(),
  provider: d.provider,
  org: d.org.trim(),
  ado_project: d.provider === 'azure_devops' ? d.ado_project.trim() : '',
  github_team_slug: d.provider === 'github' ? d.github_team_slug.trim() : '',
  default_visibility: d.default_visibility,
  allowed_visibilities: d.allowed_visibilities,
  default_branch: d.default_branch.trim(),
  branch_protection_profile_id: d.branch_protection_profile_id,
  enabled: d.enabled,
})

export type TemplateDraft = {
  id: string
  name: string
  description: string
  source: NonNullable<TemplateBody['source']>
  ref: string
  placeholders: string
  suggested_igloo_template: string
  enabled: boolean
}

export const templateDraft = (t?: RepoTemplate): TemplateDraft => ({
  id: t?.id ?? '',
  name: t?.name ?? '',
  description: t?.description ?? '',
  source: t?.source ?? 'upload',
  ref: t?.ref ?? '',
  placeholders: (t?.placeholders ?? []).join(', '),
  suggested_igloo_template: t?.suggested_igloo_template ?? '',
  enabled: t?.enabled ?? true,
})

export const templateBody = (d: TemplateDraft): TemplateBody => ({
  name: d.name.trim(),
  description: d.description.trim(),
  source: d.source,
  ref: d.ref.trim(),
  placeholders: splitList(d.placeholders),
  suggested_igloo_template: d.suggested_igloo_template.trim(),
  enabled: d.enabled,
})

export type ProtectionDraft = {
  id: string
  name: string
  description: string
  require_pull_requests: boolean
  min_reviewers: string
  block_force_push: boolean
  checks: string
}

export const protectionDraft = (p?: BranchProtection): ProtectionDraft => ({
  id: p?.id ?? '',
  name: p?.name ?? '',
  description: p?.description ?? '',
  require_pull_requests: p?.require_pull_requests ?? true,
  min_reviewers: String(p?.min_reviewers ?? 1),
  block_force_push: p?.block_force_push ?? true,
  checks: (p?.required_checks ?? []).join('\n'),
})

/** Approvals only count on a pull request, so without one the number goes as 0. */
export const protectionBody = (d: ProtectionDraft): ProtectionBody => ({
  name: d.name.trim(),
  description: d.description.trim(),
  require_pull_requests: d.require_pull_requests,
  min_reviewers: d.require_pull_requests ? Number(d.min_reviewers) : 0,
  block_force_push: d.block_force_push,
  required_checks: splitLines(d.checks),
})

/** A profile's rules in words, one each. */
export function protectionRules(p: ProtectionBody): string[] {
  const approvals = p.min_reviewers === 1 ? '1 approval' : `${p.min_reviewers} approvals`
  const checks = p.required_checks?.length ?? 0
  return [
    ...(p.require_pull_requests ? [p.min_reviewers ? `Pull requests with ${approvals}` : 'Pull requests'] : []),
    ...(p.block_force_push ? ['No force pushes'] : []),
    ...(checks ? [checks === 1 ? '1 check must pass' : `${checks} checks must pass`] : []),
  ]
}

/** What an admin must know when Iglu cannot protect branches somewhere: such repositories are left open (spec §10.1). Without Microsoft there are none on Azure DevOps. */
export function identityWarning(has: Identities, microsoft = true): string {
  const azureDevOps = has.azure_devops || !microsoft
  if (has.github && azureDevOps) return ''
  const where = !has.github && !azureDevOps ? 'GitHub or Azure DevOps' : has.github ? 'Azure DevOps' : 'GitHub'
  return `Iglu has no identity to protect branches with on ${where}. New repositories there are made without protection, with a warning on the project.`
}

/** Work kept across a fresh sign-in: an object with the draft's own text id and name, else nothing. */
export function keptCatalogDraft<T extends { id: string; name: string }>(kept: unknown, empty: T): T | undefined {
  if (typeof kept !== 'object' || kept === null) return undefined
  const k = kept as Record<string, unknown>
  if (typeof k.id !== 'string' || typeof k.name !== 'string') return undefined
  return Object.keys(empty).every((key) => typeof k[key] === typeof empty[key as keyof T]) ? (k as T) : undefined
}

export const sourceText: Record<TemplateDraft['source'], string> = {
  builtin: 'Built in',
  upload: 'Uploaded files',
  template_repo: 'Template repository',
}

export const providerText: Record<LocationDraft['provider'], string> = {
  github: 'GitHub',
  azure_devops: 'Azure DevOps',
}
