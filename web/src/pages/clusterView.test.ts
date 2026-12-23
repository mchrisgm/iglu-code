import { describe, expect, it } from 'vitest'
import { drainText, hostdText, recoverText, nodeLoadText, nodeState, parseLabels, seenText, type ClusterNode } from './clusterView'

describe('clusterView', () => {
  it('badges each state', () => {
    expect(nodeState('offline')).toEqual({ label: 'Offline', tone: 'danger' })
    expect(nodeState('active').tone).toBe('running')
  })
  it('reads labels typed with commas or spaces, once each, and refuses bad ones', () => {
    expect(parseLabels('gpu, fast-disk  GPU')).toEqual({ labels: ['gpu', 'fast-disk'] })
    expect(parseLabels('')).toEqual({ labels: [] })
    expect(parseLabels('fast_disk')).toEqual({ error: '“fast_disk” is not a label: use letters, digits and dashes, up to 32 characters.' })
    expect(parseLabels(Array.from({ length: 21 }, (_, i) => `l${i}`).join(' '))).toEqual({ error: 'A node has at most 20 labels.' })
  })
  it('says which iglu-hostd a node runs, and what became of its update', () => {
    const none = { hostd_version: '', hostd_update: '', hostd_error: '' }
    expect(hostdText(none)).toBe('')
    expect(hostdText({ ...none, hostd_version: 'v1.5.0' })).toBe('iglu-hostd: v1.5.0')
    expect(hostdText({ ...none, hostd_version: 'v1.4.0', hostd_update: 'v1.5.0' })).toBe('iglu-hostd: v1.4.0, gets v1.5.0 when the node is in maintenance')
    expect(hostdText({ hostd_version: 'v1.4.0', hostd_update: 'v1.5.0', hostd_error: 'no answer' })).toBe('iglu-hostd: v1.4.0. The update to v1.5.0 failed: no answer')
  })
  it('says when a node was last seen', () => {
    const now = new Date('2026-12-21T10:00:00Z')
    expect(seenText(undefined, now)).toBe('Never seen online')
    expect(seenText('2026-12-21T09:59:30Z', now)).toBe('Seen just now')
    expect(seenText('2026-12-21T09:50:00Z', now)).toBe('Last seen 10 minutes ago')
    expect(seenText('2026-12-21T09:00:00Z', now)).toBe('Last seen 1 hour ago')
    expect(seenText('2026-12-18T10:00:00Z', now)).toBe('Last seen 3 days ago')
  })
  it('says what a node has committed', () => {
    const n = { cores: 32, cores_committed: 6, memory_mb: 131072, memory_committed_mb: 12288 } as ClusterNode
    expect(nodeLoadText(n)).toBe('6 of 32 cores · 12 of 128 GB committed')
  })
  it('says how a drain is going', () => {
    const now = new Date('2026-12-21T10:00:00Z')
    const n = { to_move: 3, drain_at: '2026-12-21T10:07:30Z', drain_note: '' } as ClusterNode
    expect(drainText(n, now)).toBe('3 igloos left to move; running igloos move in 8 minutes.')
    expect(drainText({ ...n, to_move: 1, drain_at: '2026-12-21T09:59:00Z', drain_note: 'No node has room.' }, now)).toBe('1 igloo left to move. Held up: No node has room.')
    expect(drainText({ ...n, to_move: 0 }, now)).toBe('Nothing left to move; going into maintenance.')
  })
  it('says how a failed node’s recovery is going', () => {
    const n = { igloos: 2, recovering: false, drain_note: '' } as ClusterNode
    expect(recoverText(n)).toBe('2 igloos unavailable until the node is back or they are recovered.')
    expect(recoverText({ ...n, igloos: 1, recovering: true, drain_note: 'old-report: no backup' })).toBe('Recovering 1 igloo on other nodes. Held up: old-report: no backup')
  })
})
