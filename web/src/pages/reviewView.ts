import type { components } from '../api/schema'
import type { SettingDefinition } from '../api/client'
import { showValue } from './settingsView'
import { money } from './usageView'
import { fromWall } from '../time'

export type AccessReview = components['schemas']['AccessReview']
export type AccessReviewDraft = components['schemas']['AccessReviewDraft']
export type ReviewItem = components['schemas']['AccessReviewItem']

const DAY = 24 * 60 * 60 * 1000

/** How the person has the access, in words. */
export function howWords(item: ReviewItem): string {
  switch (item.subject_type) {
    case 'membership':
      return `Added to ${item.group_name ?? 'a group'} by hand`
    case 'external_member':
      return `Member of ${item.group_name ?? 'a group'} through a linked group of a sign-in provider`
    case 'override':
      return 'A user override'
    case 'grant':
      return 'Temporary access from a request'
    case 'role_assignment':
      return item.user_id ? 'An admin role' : `An admin role given to ${item.group_name ?? 'a group'}`
    case 'data_grant':
      return `Data access to ${item.data_detail ?? 'a source'}`
    case 'site':
      return `Site ${item.site_detail ?? ''} shared with the whole firm`
    case 'team_template':
      return `Published ${item.template_detail ?? 'a template'} as a template of ${item.group_name ?? 'a deleted group'}`
    case 'barrier_crossing':
      return `A wall crossing to work with ${item.crossing_detail ?? 'someone across a barrier'}`
    case 'pending_member':
      return item.group_id ? `Invited to ${item.group_name ?? 'a group'} but never signed in` : 'Invited with roles but never signed in'
  }
}

/** What the group gives beyond what everyone has, one line per setting (spec §13.3). */
export function givesWords(item: ReviewItem): string[] {
  return (item.group_entitlements ?? []).map((e) => `${e.label}: ${showValue({ sensitive: false, unit: e.unit } as SettingDefinition, e.value)}`)
}

/** When a removal takes effect (admins.review_remove_immediately): the page's hint and the Remove dialog's words. */
export function removalWords(atOnce: boolean): { hint: string; dialog: string } {
  return atOnce
    ? { hint: 'Removals take effect at once and cannot be undone here.', dialog: 'The access ends now. This cannot be undone here.' }
    : {
        hint: 'Removals take effect when the review closes on its due date, so you can change your mind until then.',
        dialog: 'The access ends when the review closes. Until then you can keep it instead.',
      }
}

/** Whether nothing shows the person used Iglu in the last 60 days: the reviewer's "inactive" filter (spec §13.3). */
export function inactive(item: ReviewItem, now = Date.now()): boolean {
  const last = [item.last_login_at, item.last_igloo_activity_at].filter((t): t is string => !!t).map((t) => Date.parse(t))
  return item.user_id !== undefined && (last.length === 0 || now - Math.max(...last) >= 60 * DAY)
}

/** Items a reviewer can decide: members through a linked group are shown for information only. */
/** The person's required training in words (spec §29.3), for beside them in a review; none when nothing is required. */
export function trainingWords(item: ReviewItem): string | undefined {
  const t = item.training
  if (!t) return undefined
  const passed = `Training ${t.passed} of ${t.required} passed`
  return t.overdue > 0 ? `${passed}, ${t.overdue} overdue` : passed
}

const list = new Intl.ListFormat('en', { type: 'conjunction' })

/** What the person's igloos cost this quarter; none while usage has no price. */
export function costWords(item: ReviewItem): string | undefined {
  const costs = item.cost_this_quarter
  if (!costs) return undefined
  return costs.length ? `Cost ${list.format(costs.map((c) => money(c.amount, c.currency)))} this quarter` : 'No cost this quarter'
}

export const decidable = (item: ReviewItem) => item.subject_type !== 'external_member'

/** How far each open review has come, for the progress line. */
export function progress(items: ReviewItem[]): { id: string; name: string; due: string; decided: number; total: number }[] {
  const by = new Map<string, { id: string; name: string; due: string; decided: number; total: number }>()
  for (const i of items.filter(decidable)) {
    const p = by.get(i.review_id) ?? { id: i.review_id, name: i.review_name, due: i.due_at, decided: 0, total: 0 }
    p.total++
    if (i.decision) p.decided++
    by.set(i.review_id, p)
  }
  return [...by.values()]
}

/** "Due in 3 days", "Due tomorrow", "Due today" or "Overdue". */
export function dueWords(due: string, now = Date.now()): string {
  const days = Math.ceil((Date.parse(due) - now) / DAY)
  if (days < 0) return 'Overdue'
  if (days === 0) return 'Due today'
  if (days === 1) return 'Due tomorrow'
  return `Due in ${days} days`
}

export type Filter = { review: string; inactiveOnly: boolean; undecidedOnly: boolean }

export const noFilter: Filter = { review: '', inactiveOnly: false, undecidedOnly: false }

export function filtered(items: ReviewItem[], f: Filter, now = Date.now()): ReviewItem[] {
  return items.filter(
    (i) => (!f.review || i.review_id === f.review) && (!f.inactiveOnly || inactive(i, now)) && (!f.undecidedOnly || (decidable(i) && !i.decision)),
  )
}

/** Items by the group they are listed under, groups by name, then everything outside a group. */
export function byGroup(items: ReviewItem[]): { key: string; title: string; items: ReviewItem[] }[] {
  const groups = new Map<string, { key: string; title: string; items: ReviewItem[] }>()
  for (const i of items) {
    const inGroup = i.subject_type === 'membership' || i.subject_type === 'external_member' || (i.subject_type === 'pending_member' && !!i.group_id)
    const key = inGroup ? (i.group_id ?? '') : 'other'
    const title = inGroup ? (i.group_name ?? 'A group') : 'Other access'
    const g = groups.get(key) ?? { key, title, items: [] }
    g.items.push(i)
    groups.set(key, g)
  }
  return [...groups.values()].sort((a, b) => (a.key === 'other' ? 1 : b.key === 'other' ? -1 : a.title.localeCompare(b.title)))
}

export const ruleWords: Record<AccessReview['reviewer_rule'], string> = {
  group_owners: 'Group owners',
  managers: 'Managers',
  named_users: 'Named people',
}

export const cadenceWords: Record<AccessReview['cadence'], string> = {
  one_off: 'Once',
  quarterly: 'Every quarter',
  semiannual: 'Every six months',
  annual: 'Every year',
}

export const statusWords: Record<AccessReview['status'], string> = {
  scheduled: 'Scheduled',
  open: 'Open',
  closed: 'Closed',
}

/** What the item's decision is, in words, for the list and the admin page. */
export function decisionWords(item: ReviewItem): string {
  if (!decidable(item)) return 'For information'
  if (!item.decision) return 'Not decided'
  const auto = item.decided_by ? '' : ' (no response)'
  if (item.decision === 'keep') return `Kept${auto}`
  if (item.apply_error) return `Not removed: ${item.apply_error.replace(/^Not removed: /, '')}`
  return item.applied_at ? `Removed${auto}` : `To be removed${auto}`
}

/** A draft with the dates as the form's date inputs give them (YYYY-MM-DD, midnight on the firm’s clock). */
export function draftFrom(form: { name: string; scope: 'all' | 'groups'; groups: string[]; rule: AccessReview['reviewer_rule']; reviewers: string[]; cadence: AccessReview['cadence']; start: string; due: string; auto: AccessReview['auto_action_on_no_response'] }): AccessReviewDraft {
  const draft: AccessReviewDraft = {
    name: form.name.trim(),
    reviewer_rule: form.rule,
    cadence: form.cadence,
    start_at: fromWall(`${form.start}T00:00:00`) ?? '',
    due_at: fromWall(`${form.due}T00:00:00`) ?? '',
    auto_action_on_no_response: form.auto,
  }
  if (form.scope === 'groups') draft.group_ids = form.groups
  if (form.rule === 'named_users') draft.reviewer_ids = form.reviewers
  return draft
}

/** What is wrong with the form, by field, before it is sent. */
export function draftProblems(form: Parameters<typeof draftFrom>[0], now = Date.now()): Partial<Record<'name' | 'groups' | 'reviewers' | 'start' | 'due', string>> {
  const p: Partial<Record<'name' | 'groups' | 'reviewers' | 'start' | 'due', string>> = {}
  if (!form.name.trim()) p.name = 'Give the review a name.'
  if (form.scope === 'groups' && form.groups.length === 0) p.groups = 'Choose at least one group, or review everything.'
  if (form.rule === 'named_users' && form.reviewers.length === 0) p.reviewers = 'Choose at least one reviewer.'
  if (!form.start) p.start = 'Choose when the review starts.'
  if (!form.due) p.due = 'Choose when it is due.'
  else if (form.start && form.due <= form.start) p.due = 'The due date must come after the start.'
  else if (form.auto === 'remove' && Date.parse(`${form.due}T00:00:00`) < Math.max(Date.parse(`${form.start}T00:00:00`) || 0, now) + 7 * 86_400_000)
    p.due = 'To remove unanswered access, choose a date at least 8 days after today and at least 7 days after the start.'
  return p
}
