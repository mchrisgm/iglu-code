import type { Me } from '../api/client'
import type { components } from '../api/schema'
import { seesRequests } from './accessView'
import { adminSections, homeSections, opens } from './adminNav'

export type SearchResult = components['schemas']['SearchResult']
export type SearchResults = components['schemas']['SearchResults']
export type SearchType = components['schemas']['SearchType']

/** Each type's group heading (spec §29.2). */
export const groupName: Record<SearchType, string> = {
  igloo: 'Your igloos',
  project: 'Projects',
  repo: 'Repositories',
  site: 'Sites',
  site_name: 'Reserved names',
  job: 'Jobs',
  data_source: 'Data sources',
  person: 'People',
  help: 'Help',
  setting: 'Settings',
  setting_category: 'Settings sections',
  group: 'Groups',
  policy: 'Policies',
  role: 'Roles',
  template: 'Templates',
  change_request: 'Change requests',
  alert: 'Alerts',
}

/** What choosing an option does. */
export type Act =
  | { kind: 'go'; to: string }
  | { kind: 'site'; address: string }
  | { kind: 'start'; igloo: string }
  | { kind: 'help'; section: string }
  | { kind: 'request'; source: string }
  | { kind: 'copy'; text: string }
  | { kind: 'new-igloo'; repo?: { provider: 'github' | 'azure_devops'; full_name: string } }
  | { kind: 'finish-all' }
  | { kind: 'report-problem' }

/** One choice in the palette, with the keyboard path Enter takes. */
export type Option = { key: string; label: string; detail?: string; act: Act; result?: SearchResult }

/** The choices a result offers, the main one first. */
export function resultOptions(r: SearchResult): Option[] {
  const key = `${r.type}:${r.id}`
  const base = { result: r, detail: r.subtitle || undefined }
  switch (r.type) {
    case 'igloo': {
      const out: Option[] = [{ ...base, key, label: r.title, act: { kind: 'go', to: r.link ?? `/igloos/${r.id}` } }]
      if (r.status === 'stopped' || r.status === 'saved') out.push({ ...base, key: `${key}:start`, label: `Start igloo ${r.title}`, act: { kind: 'start', igloo: r.id } })
      return out
    }
    case 'site':
      return [
        ...(r.address ? [{ ...base, key: `${key}:open`, label: `Open site ${r.title}`, act: { kind: 'site', address: r.address } } as Option] : []),
        // No page: another person's site that a scoped admin may only open.
        ...(r.link ? [{ ...base, key, label: r.address ? `Manage site ${r.title}` : r.title, act: { kind: 'go', to: r.link } } as Option] : []),
      ]
    case 'help':
      return [{ ...base, key, label: r.title, detail: 'Help', act: { kind: 'help', section: r.id } }]
    case 'setting_category':
      return [{ ...base, key, label: `Go to Settings → ${r.title}`, detail: undefined, act: { kind: 'go', to: r.link! } }]
    case 'repo':
      // A repository of no project: from the person's provider list (spec §29.2).
      if (!r.link) {
        const provider = r.id.startsWith('azure_devops ') ? 'azure_devops' : 'github'
        return [{ ...base, key, label: `Open ${r.title} in a new igloo`, act: { kind: 'new-igloo', repo: { provider, full_name: r.title } } }]
      }
      break
    case 'data_source':
      if (!r.link) return [{ ...base, key, label: `Request access to ${r.title}`, act: { kind: 'request', source: r.id } }]
      break
    case 'person':
      if (!r.link) return [{ ...base, key, label: r.title, detail: [r.subtitle, 'Enter copies the name'].filter(Boolean).join(' · '), act: { kind: 'copy', text: r.title } }]
      break
  }
  return r.link ? [{ ...base, key, label: r.title, act: { kind: 'go', to: r.link } }] : []
}

/** The palette's own actions and pages, for the person and what they can open. */
export function staticOptions(me: Me): Option[] {
  const pages: [string, string][] = [
    ['Dashboard', '/'],
    ['Projects', '/projects'],
    ['Repos', '/repos'],
    ...(me.jobs ? ([['My jobs', '/jobs']] as [string, string][]) : []),
    ...(me.team_templates ? ([['Team templates', '/team-templates']] as [string, string][]) : []),
    ...(me.home ? [] : ([['Shared with me', '/shared']] as [string, string][])),
    ['Usage', '/usage'],
    ['Learn', '/learn'],
    ['Profile', '/profile'],
    ['Notifications', '/notifications'],
    ...(seesRequests(me) ? ([['Requests', '/requests']] as [string, string][]) : []),
    ...(me.approvals > 0 ? ([['My approvals', '/approvals']] as [string, string][]) : []),
    ...(me.review_items > 0 ? ([['Reviews', '/reviews']] as [string, string][]) : []),
    ...(me.home ? homeSections : []).map((s): [string, string] => [`Home settings → ${s.name}`, s.to]),
    ...adminSections.filter((s) => opens(me, s)).map((s): [string, string] => [`${me.home ? 'Home settings' : 'Admin'} → ${s.name}`, s.to]),
  ]
  return [
    { key: 'new-igloo', label: 'New igloo', act: { kind: 'new-igloo' } },
    { key: 'new-project', label: 'New project', act: { kind: 'go', to: '/projects/new' } },
    { key: 'finish-all', label: 'Finish all my running igloos', act: { kind: 'finish-all' } },
    ...(me.home ? [] : [{ key: 'report-problem', label: 'Report a problem', act: { kind: 'report-problem' } } satisfies Option]),
    ...pages.map(([name, to]): Option => ({ key: `page:${to}`, label: `Go to ${name}`, act: { kind: 'go', to } })),
  ]
}

/** Whether every word typed appears in the label, whatever the case. */
export const matches = (label: string, q: string) => {
  const l = label.toLowerCase()
  return q.toLowerCase().split(/\s+/).filter(Boolean).every((w) => l.includes(w))
}

/** "3 results" for the live region. */
export const countText = (n: number) => (n === 0 ? 'No results' : n === 1 ? '1 result' : `${n} results`)
