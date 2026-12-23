import type { components } from '../api/schema'

export type ClusterNode = components['schemas']['ClusterNode']
export type ClusterNodes = { nodes: ClusterNode[]; can_manage: boolean }
export type NodeIgloo = components['schemas']['NodeIgloo']
export type Orphan = components['schemas']['IglooOrphan']

/** A node's state as a badge (spec §15.3). */
export const nodeState = (state: ClusterNode['state']): { label: string; tone: 'running' | 'neutral' | 'info' | 'danger' } =>
  ({
    active: { label: 'Active', tone: 'running' },
    draining: { label: 'Draining', tone: 'info' },
    maintenance: { label: 'Maintenance', tone: 'neutral' },
    offline: { label: 'Offline', tone: 'danger' },
  })[state] as { label: string; tone: 'running' | 'neutral' | 'info' | 'danger' }

const label = /^[a-z0-9][a-z0-9-]{0,31}$/

/** Reads labels typed with commas or spaces: the list, or what is wrong with it. */
export function parseLabels(text: string): { labels: string[] } | { error: string } {
  const labels = [...new Set(text.split(/[\s,]+/).filter(Boolean).map((l) => l.toLowerCase()))]
  const bad = labels.find((l) => !label.test(l))
  if (bad) return { error: `“${bad}” is not a label: use letters, digits and dashes, up to 32 characters.` }
  if (labels.length > 20) return { error: 'A node has at most 20 labels.' }
  return { labels }
}

/** The node's iglu-hostd: its version, and the newer one it gets or could not get (spec §15.4); nothing for a node without one. */
export function hostdText(n: Pick<ClusterNode, 'hostd_version' | 'hostd_update' | 'hostd_error'>): string {
  if (!n.hostd_version && !n.hostd_update) return ''
  const has = `iglu-hostd: ${n.hostd_version || 'an old version'}`
  if (n.hostd_error) return `${has}. The update${n.hostd_update && ` to ${n.hostd_update}`} failed: ${n.hostd_error}`
  return n.hostd_update ? `${has}, gets ${n.hostd_update} when the node is in maintenance` : has
}

/** How long ago a node was last seen online. */
export function seenText(lastSeen: string | undefined, now = new Date()): string {
  if (!lastSeen) return 'Never seen online'
  const minutes = Math.floor((now.getTime() - new Date(lastSeen).getTime()) / 60000)
  if (minutes < 2) return 'Seen just now'
  if (minutes < 60) return `Last seen ${minutes} minutes ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 48) return `Last seen ${hours} ${hours === 1 ? 'hour' : 'hours'} ago`
  return `Last seen ${Math.floor(hours / 24)} days ago`
}

/** A node's committed cores and memory against its size. */
export function nodeLoadText(n: ClusterNode): string {
  const gb = (mb: number) => Math.round(mb / 1024)
  return `${n.cores_committed} of ${n.cores} cores · ${gb(n.memory_committed_mb)} of ${gb(n.memory_mb)} GB committed`
}

/** A draining node's progress: what is left, when running igloos move, and what holds it up. */
export function drainText(n: ClusterNode, now = new Date()): string {
  if (n.to_move === 0) return 'Nothing left to move; going into maintenance.'
  const left = `${n.to_move} ${n.to_move === 1 ? 'igloo' : 'igloos'} left to move`
  const minutes = n.drain_at ? Math.ceil((new Date(n.drain_at).getTime() - now.getTime()) / 60000) : 0
  const when = minutes > 0 ? `; running igloos move in ${minutes} ${minutes === 1 ? 'minute' : 'minutes'}` : ''
  return `${left}${when}.${n.drain_note ? ` Held up: ${n.drain_note}` : ''}`
}

/** A failed node's igloos: how many are left, and whether recovery is under way or held up. */
export function recoverText(n: ClusterNode): string {
  const count = `${n.igloos} ${n.igloos === 1 ? 'igloo' : 'igloos'}`
  if (!n.recovering) return `${count} unavailable until the node is back or they are recovered.`
  return `Recovering ${count} on other nodes.${n.drain_note ? ` Held up: ${n.drain_note}` : ''}`
}
