import type { components } from '../api/schema'
import { changeTitle } from './changeView'

export type Approval = components['schemas']['Approval']

/** What kind of request it is, for its badge. */
export const approvalKinds: Record<Approval['kind'], string> = {
  access: 'Access',
  data: 'Data',
  download: 'Download',
  duplicate: 'Duplicate',
  export: 'Export',
  transfer: 'Transfer',
  template: 'Team template',
  publish: 'Publish',
  change: 'Change',
  crossing: 'Barrier crossing',
}

/** What is asked, in words: "Dave Diaz: download 3 files from alpha". */
export function approvalTitle(a: Pick<Approval, 'kind' | 'requester' | 'subject'>): string {
  if (a.kind === 'transfer') return `${a.requester} offers you the igloo ${a.subject}`
  const [n, from] = a.subject.split(' from ', 2)
  const what = {
    access: () => `more access: ${a.subject}`,
    data: () => `access to ${a.subject}`,
    download: () => `download ${n} ${n === '1' ? 'file' : 'files'} from ${from}`,
    duplicate: () => `duplicate the igloo ${a.subject}`,
    export: () => `export the work folder of ${a.subject}`,
    publish: () => `publish the site ${a.subject}`,
    template: () => `share the team template ${a.subject}`,
    change: () => changeTitle({ operation: a.subject }).replace(/^./, (c) => c.toLowerCase()),
    crossing: () => `cross ${a.subject}`,
  }[a.kind]()
  return `${a.requester}: ${what}`
}
